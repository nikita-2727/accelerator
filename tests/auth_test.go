package tests

import (
	"strings"
	"testing"
	"time"

	"accelerator/internal/core/config"
	"accelerator/internal/tools"
)

func testAuthConfig() *config.Config {
	return &config.Config{
		JWTAccessSecret:        "test-access-secret",
		JWTRefreshSecret:       "test-refresh-secret",
		AccessTime:             15 * time.Minute,
		RefreshTime:            24 * time.Hour,
		GeneratePasswordLength: 12,
	}
}

// Пароль должен хешироваться bcrypt и сравниваться без ложных срабатываний.
func TestPasswordHash(t *testing.T) {
	hash, err := tools.GeneratePasswordHash("correct horse battery staple")
	if err != nil {
		t.Fatalf("GeneratePasswordHash: %v", err)
	}
	if !tools.ComparePasswordHash(hash, "correct horse battery staple") {
		t.Fatal("valid password rejected")
	}
	if tools.ComparePasswordHash(hash, "wrong password") {
		t.Fatal("wrong password accepted")
	}
}

// Временный пароль генерируется нужной длины и только из разрешённых символов.
func TestGeneratePassword(t *testing.T) {
	cfg := testAuthConfig()
	password, err := tools.GeneratePassword(cfg)
	if err != nil {
		t.Fatalf("GeneratePassword: %v", err)
	}
	if len(password) != cfg.GeneratePasswordLength {
		t.Fatalf("password length = %d, want %d", len(password), cfg.GeneratePasswordLength)
	}
	for _, r := range password {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", r) {
			t.Fatalf("unexpected character %q in password", r)
		}
	}
}

// Access- и refresh-токены должны содержать нужные claims и проверяться
// тем же секретом, которым подписаны.
func TestJWTTokenRoundTrip(t *testing.T) {
	cfg := testAuthConfig()
	tokens, err := tools.GenerateJWTToken("user-1", "admin", cfg)
	if err != nil {
		t.Fatalf("GenerateJWTToken: %v", err)
	}

	userID, role, err := tools.ParseAccessToken(tokens.AccessToken, cfg)
	if err != nil {
		t.Fatalf("ParseAccessToken: %v", err)
	}
	if userID != "user-1" || role != "admin" {
		t.Fatalf("access claims = (%q, %q), want (user-1, admin)", userID, role)
	}

	refreshUserID, jti, err := tools.ParseRefreshToken(tokens.RefreshToken, cfg)
	if err != nil {
		t.Fatalf("ParseRefreshToken: %v", err)
	}
	if refreshUserID != "user-1" {
		t.Fatalf("refresh userID = %q, want user-1", refreshUserID)
	}
	if jti != tokens.RefreshJTI {
		t.Fatalf("refresh jti = %q, want %q", jti, tokens.RefreshJTI)
	}

	if _, _, err := tools.ParseAccessToken(tokens.AccessToken, &config.Config{JWTAccessSecret: "wrong"}); err == nil {
		t.Fatal("token accepted with wrong secret")
	}
}

// Хеш токена нужен для хранения в sessions: сравниваем без утечки исходника.
func TestTokenHash(t *testing.T) {
	token := "some-refresh-token"
	hash := tools.GenerateTokenHash(token)
	if !tools.CompareTokenHash(hash, token) {
		t.Fatal("token hash mismatch")
	}
	if tools.CompareTokenHash(hash, token+"x") {
		t.Fatal("different token accepted")
	}
}

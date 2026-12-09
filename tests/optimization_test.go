package tests

import (
	"os"
	"strings"
	"testing"

	"accelerator/internal/core/config"
	"accelerator/internal/domains"
)

// Проверяем, что оптимизация под 4 ГБ VRAM не разъехалась:
// denoise и summarize не должны занимать GPU, diarize/transcribe — должны.
func TestOptimizedStageQuotas(t *testing.T) {
	quotas := config.StageQuotas

	denoise := quotas[string(domains.StatusProcessingDenoise)]
	if denoise.VRAMGB != 0 || denoise.GPUPercent != 0 {
		t.Errorf("denoise must not use GPU, got VRAM=%d GPU=%d", denoise.VRAMGB, denoise.GPUPercent)
	}
	if denoise.RAMGB <= 0 {
		t.Error("denoise must reserve RAM for ffmpeg")
	}

	summarize := quotas[string(domains.StatusProcessingSummarize)]
	if summarize.VRAMGB != 0 || summarize.GPUPercent != 0 {
		t.Errorf("summarize must not use GPU, got VRAM=%d GPU=%d", summarize.VRAMGB, summarize.GPUPercent)
	}

	for _, status := range []domains.TaskStatus{
		domains.StatusProcessingDiarize,
		domains.StatusProcessingTranscribe,
	} {
		quota := quotas[string(status)]
		if quota.VRAMGB <= 0 || quota.GPUPercent <= 0 {
			t.Errorf("%s must use GPU, got VRAM=%d GPU=%d", status, quota.VRAMGB, quota.GPUPercent)
		}
		if quota.VRAMGB > 4 {
			t.Errorf("%s VRAM quota %d exceeds target 4 GB", status, quota.VRAMGB)
		}
	}

	// Сумма RAM-квот должна влезать в TOTAL_RAM_GB=12 из .env.prod.optimization.
	var totalRAM int
	for _, quota := range quotas {
		totalRAM += quota.RAMGB
	}
	if totalRAM > 12 {
		t.Errorf("sum of RAM quotas = %d, want <= 12", totalRAM)
	}
}

// Оценка времени не должна делить на ноль для новых оптимизированных стадий.
func TestOptimizedProcessingRates(t *testing.T) {
	for _, stage := range *config.LoadStageConfig() {
		if rate := config.MinutesOfAudioPerMinuteOfProcessing[stage.StatusProcessing]; rate <= 0 {
			t.Errorf("stage %s has no positive processing rate", stage.Name)
		}
	}
}

// .env.example должен содержать все переменные, без которых оптимизированный
// стек не запустится: opencode, ASR и переключатель устройства диаризации.
func TestOptimizationEnvTemplate(t *testing.T) {
	data, err := os.ReadFile("../.env.example")
	if err != nil {
		t.Fatalf("read .env.example: %v", err)
	}
	env := string(data)

	for _, key := range []string{
		"TOTAL_VRAM_GB=\"4\"",
		"TOTAL_RAM_GB=\"12\"",
		"MAX_UPLOAD_WORKERS=\"5\"",
		"HOST_BIND_IP=\"127.0.0.1\"",
		"FRONTEND_HOST_PORT=\"8080\"",
		"OPENCODE_PORT=\"4096\"",
		"ASR_MODEL=\"large-v3-turbo\"",
		"ASR_COMPUTE_TYPE=\"int8_float16\"",
		"DIARIZE_DEVICE=\"auto\"",
		"WARMUP_MODELS=\"true\"",
		"OPENCODE_PASSWORD=",
		"OPENCODE_GO_KEY=",
		"SUMMARY_MODEL=\"opencode-go/deepseek-v4.1-flash\"",
		"SUMMARY_AGENT=\"meeting-summary\"",
		"SUMMARY_TIMEOUT_SECONDS=",
	} {
		if !strings.Contains(env, key) {
			t.Errorf(".env.example is missing %q", key)
		}
	}
}

// Модели должны скачиваться на старте контейнера, а не на первом запросе.
func TestModelWarmupScripts(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"../ai/transcribe/entrypoint.sh", "download_model"},
		{"../ai/diarize/entrypoint.sh", "from_pretrained"},
		{"../ai/opencode/entrypoint.sh", "OPENCODE_GO_KEY"},
	}
	for _, tc := range cases {
		data, err := os.ReadFile(tc.path)
		if err != nil {
			t.Fatalf("read %s: %v", tc.path, err)
		}
		if !strings.Contains(string(data), tc.want) {
			t.Errorf("%s does not contain %q", tc.path, tc.want)
		}
	}
}

// В local/nginx не должно остаться контейнеров nginx/certbot: TLS и прокси
// живут на хосте, а compose только публикует порты на localhost.
func TestComposeHasNoNginxContainers(t *testing.T) {
	data, err := os.ReadFile("../docker-compose.yml")
	if err != nil {
		t.Fatalf("read docker-compose.yml: %v", err)
	}
	compose := string(data)
	for _, forbidden := range []string{"accelerator-nginx", "certbot-init", "certbot-renew", "reload-nginx"} {
		if strings.Contains(compose, forbidden) {
			t.Errorf("docker-compose.yml still contains %q", forbidden)
		}
	}
	for _, want := range []string{"HOST_BIND_IP", "FRONTEND_HOST_PORT", "OPENCODE_PORT"} {
		if !strings.Contains(compose, want) {
			t.Errorf("docker-compose.yml is missing %q", want)
		}
	}
}

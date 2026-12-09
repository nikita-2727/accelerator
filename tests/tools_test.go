package tests

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"accelerator/internal/domains"
	"accelerator/internal/tools"
)

// Проверяем ручную детекцию аудио: m4a с телефона и mp3 с кадром 0xFFF3
// раньше отваливались, хотя ffmpeg их прекрасно читает.
func TestDetectAudioMIME(t *testing.T) {
	cases := []struct {
		name string
		head []byte
		want string
		ok   bool
	}{
		{"mp3 id3", []byte("ID3\x04\x00\x00"), "audio/mpeg", true},
		{"mp3 frame sync", []byte{0xFF, 0xF3, 0x64, 0x00}, "audio/mpeg", true},
		{"aac adts", []byte{0xFF, 0xF1, 0x50, 0x80}, "audio/aac", true},
		{"wav", []byte("RIFF\x00\x00\x00\x00WAVE"), "audio/x-wav", true},
		{"m4a", []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'M', '4', 'A', ' '}, "audio/m4a", true},
		{"unknown", []byte("hello"), "", false},
		{"empty", nil, "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := tools.DetectAudioMIME(tc.head)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v (mime %q)", ok, tc.ok, got)
			}
			if ok && got != tc.want {
				t.Fatalf("mime = %q, want %q", got, tc.want)
			}
		})
	}
}

// Дополнительный промпт приходит с фронта как JSON-массив секций.
// Валидатор должен пропускать корректную структуру и резать мусор.
func TestValidateAdditionalPrompt(t *testing.T) {
	valid := json.RawMessage(`[{"title":"Задачи","prompt":"Выпиши поручения"}]`)
	if err := tools.ValidateAdditionalPrompt(valid); err != nil {
		t.Fatalf("valid prompt rejected: %v", err)
	}

	bad := []struct {
		name string
		raw  json.RawMessage
	}{
		{"empty", nil},
		{"empty array", json.RawMessage(`[]`)},
		{"object", json.RawMessage(`{"title":"T"}`)},
		{"missing title", json.RawMessage(`[{"prompt":"P"}]`)},
		{"broken json", json.RawMessage(`[`)},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if err := tools.ValidateAdditionalPrompt(tc.raw); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

// Собираем итоговый промпт из основного текста и дополнительных секций.
func TestBuildFullPrompt(t *testing.T) {
	got := tools.BuildFullPrompt(&domains.TaskPatternPrompts{
		Prompt:           "Основной промпт",
		AdditionalPrompt: json.RawMessage(`[{"title":"Задачи","prompt":"Выпиши поручения"}]`),
	})
	want := "Основной промпт\n\nЗадачи:\nВыпиши поручения"
	if got != want {
		t.Fatalf("BuildFullPrompt() = %q, want %q", got, want)
	}

	got = tools.BuildFullPrompt(&domains.TaskPatternPrompts{Prompt: "Только основной"})
	if got != "Только основной" {
		t.Fatalf("BuildFullPrompt() without additional = %q", got)
	}
}

// Проверяем, что ffprobe-обёртка реально считает длительность.
// Если ffprobe нет в окружении (например, в минимальном CI), тест скипается.
func TestGetAudioDurationSeconds(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}

	path := filepath.Join(t.TempDir(), "one-second.wav")
	if err := writeSilentWAV(path, 1); err != nil {
		t.Fatalf("write wav: %v", err)
	}

	duration, err := tools.GetAudioDurationSeconds(context.Background(), path, 5*time.Second)
	if err != nil {
		t.Fatalf("GetAudioDurationSeconds: %v", err)
	}
	if duration != 1 {
		t.Fatalf("duration = %d, want 1", duration)
	}
}

// Минимальный WAV 44.1 кГц, моно, 16 бит — достаточно для проверки ffprobe.
func writeSilentWAV(path string, seconds int) error {
	const (
		sampleRate = 44100
		channels   = 1
		bits       = 16
	)
	dataSize := sampleRate * channels * (bits / 8) * seconds
	buf := make([]byte, 44+dataSize)

	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], channels)
	binary.LittleEndian.PutUint32(buf[24:28], sampleRate)
	binary.LittleEndian.PutUint32(buf[28:32], sampleRate*channels*(bits/8))
	binary.LittleEndian.PutUint16(buf[32:34], channels*(bits/8))
	binary.LittleEndian.PutUint16(buf[34:36], bits)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataSize))

	return os.WriteFile(path, buf, 0o644)
}

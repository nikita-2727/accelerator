package tests

import (
	"testing"
	"time"

	"accelerator/internal/core/config"
	"accelerator/internal/domains"
)

// Проверяем, что ключи объектов не разъехались: по ним пайплайн ищет файлы
// в MinIO, и любая опечатка здесь ломает сразу несколько стадий.
func TestObjectKeys(t *testing.T) {
	const groupID, taskID = "group-1", "task-1"

	cases := []struct {
		name string
		got  string
		want string
	}{
		{"upload", config.UploadKey(groupID, taskID), "uploads/group-1/task-1/audio.wav"},
		{"denoised", config.DenoisedKey(groupID, taskID), "results/group-1/task-1/denoised.wav"},
		{"transcript", config.TranscriptKey(groupID, taskID), "results/group-1/task-1/transcript.srt"},
		{"diarization", config.DiarizationKey(groupID, taskID), "results/group-1/task-1/diarization.json"},
		{"summary", config.SummaryKey(groupID, taskID), "results/group-1/task-1/summary.md"},
	}

	for _, tc := range cases {
		if tc.got != tc.want {
			t.Fatalf("%s key = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}

// Каждая стадия обязана иметь ненулевую квоту и оценку скорости.
// Этот тест поймал бы баг с pending_diarize вместо processing_diarize,
// из-за которого диаризация не занимала GPU и могла уронить VRAM.
func TestStageConfigHasQuotaAndRate(t *testing.T) {
	stages := config.LoadStageConfig()
	if len(*stages) == 0 {
		t.Fatal("stage config is empty")
	}

	for _, stage := range *stages {
		if stage.Quota.VRAMGB == 0 && stage.Quota.RAMGB == 0 && stage.Quota.GPUPercent == 0 {
			t.Errorf("stage %s has zero resource quota", stage.Name)
		}
		if config.MinutesOfAudioPerMinuteOfProcessing[stage.StatusProcessing] <= 0 {
			t.Errorf("stage %s has no processing rate for status %q", stage.Name, stage.StatusProcessing)
		}
		if stage.InputKeyFunc == nil || stage.OutputKeyFunc == nil {
			t.Errorf("stage %s has nil key functions", stage.Name)
		}
		if stage.NextStatus == "" || stage.StatusError == "" {
			t.Errorf("stage %s has empty next/error status", stage.Name)
		}
	}
}

// Проверяем, что конфиг читает числа и длительности из окружения так,
// как этого ждут остальные части приложения.
func TestLoadConfigFromEnv(t *testing.T) {
	t.Setenv("SIZE_LIMIT_AUDIO_MB", "512")
	t.Setenv("AI_WORKERS_MAX_ATTEMPTS", "4")
	t.Setenv("LIMIT_AUDIO_URL_MINUTS", "90")
	t.Setenv("LIMIT_UPLOAD_AUDIO_MINUTE", "45")

	cfg := config.LoadConfig()

	if cfg.SizeLimitAudioMB != 512 {
		t.Errorf("SizeLimitAudioMB = %d, want 512", cfg.SizeLimitAudioMB)
	}
	if cfg.AIWorkersMaxAttempts != 4 {
		t.Errorf("AIWorkersMaxAttempts = %d, want 4", cfg.AIWorkersMaxAttempts)
	}
	if cfg.LimitAudioURLMinuts != 90*time.Minute {
		t.Errorf("LimitAudioURLMinuts = %v, want 90m", cfg.LimitAudioURLMinuts)
	}
	if cfg.LimitUploadAudioMinutes != 45*time.Minute {
		t.Errorf("LimitUploadAudioMinutes = %v, want 45m", cfg.LimitUploadAudioMinutes)
	}
}

// Быстрая проверка, что статусы этапов в конфиге действительно ссылаются
// на доменные константы, а не на строки, которые кто-то переименовал.
func TestStageStatusesMatchDomains(t *testing.T) {
	want := map[string]string{
		"denoise":    string(domains.StatusProcessingDenoise),
		"diarize":    string(domains.StatusProcessingDiarize),
		"transcribe": string(domains.StatusProcessingTranscribe),
		"summarize":  string(domains.StatusProcessingSummarize),
	}

	for _, stage := range *config.LoadStageConfig() {
		if got := want[stage.Name]; got != stage.StatusProcessing {
			t.Errorf("stage %s processing status = %q, want %q", stage.Name, stage.StatusProcessing, got)
		}
	}
}

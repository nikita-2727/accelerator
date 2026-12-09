package tests

import (
	"testing"

	"accelerator/internal/domains"
)

// Проверяем полный жизненный цикл задачи: каждая стадия должна вести
// строго к следующей, иначе пайплайн зациклится или потеряет задачу.
func TestTaskStatusNextStatus(t *testing.T) {
	chain := []domains.TaskStatus{
		domains.StatusProcessingUpload,
		domains.StatusPendingDenoise,
		domains.StatusProcessingDenoise,
		domains.StatusPendingDiarize,
		domains.StatusProcessingDiarize,
		domains.StatusPendingTranscribe,
		domains.StatusProcessingTranscribe,
		domains.StatusPendingSummarize,
		domains.StatusProcessingSummarize,
		domains.StatusDone,
	}

	for i := 0; i < len(chain)-1; i++ {
		if got := chain[i].NextStatus(); got != chain[i+1] {
			t.Fatalf("%s.NextStatus() = %s, want %s", chain[i], got, chain[i+1])
		}
	}
	if got := domains.StatusDone.NextStatus(); got != "" {
		t.Fatalf("done.NextStatus() = %q, want empty", got)
	}
}

// processing-статусы должны считаться активной обработкой, pending — ожиданием.
// Это используется и в UI, и в расчёте примерного времени.
func TestTaskStatusFlags(t *testing.T) {
	processing := []domains.TaskStatus{
		domains.StatusProcessingUpload,
		domains.StatusProcessingDenoise,
		domains.StatusProcessingDiarize,
		domains.StatusProcessingTranscribe,
		domains.StatusProcessingSummarize,
	}
	pending := []domains.TaskStatus{
		domains.StatusPendingDenoise,
		domains.StatusPendingDiarize,
		domains.StatusPendingTranscribe,
		domains.StatusPendingSummarize,
	}

	for _, status := range processing {
		if !status.IsProcessing() {
			t.Errorf("%s should be processing", status)
		}
		if status.IsPending() {
			t.Errorf("%s should not be pending", status)
		}
	}
	for _, status := range pending {
		if !status.IsPending() {
			t.Errorf("%s should be pending", status)
		}
		if status.IsProcessing() {
			t.Errorf("%s should not be processing", status)
		}
	}

	if domains.StatusDone.IsProcessing() || domains.StatusDone.IsPending() {
		t.Error("done should be neither processing nor pending")
	}
}

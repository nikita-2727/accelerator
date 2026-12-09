package tests

import (
	"context"
	"testing"
	"time"

	"accelerator/internal/core/config"
	"accelerator/internal/worker"
)

// Ресурсный менеджер должен выдавать квоту и возвращать её обратно,
// иначе после первой же задачи стадия навсегда заблокируется.
func TestResourceManagerAcquireRelease(t *testing.T) {
	manager := worker.NewResourceManager(2, 2)
	quota := config.ResourceQuota{VRAMGB: 1, GPUPercent: 50, CPUPercent: 10, RAMGB: 1}

	if err := manager.AcquireWithContext(context.Background(), quota); err != nil {
		t.Fatalf("AcquireWithContext: %v", err)
	}
	manager.Release(quota)

	// после Release квоту снова можно занять
	if err := manager.AcquireWithContext(context.Background(), quota); err != nil {
		t.Fatalf("second AcquireWithContext: %v", err)
	}
	manager.Release(quota)
}

// Если ресурсов нет, ожидание должно прерываться контекстом, а не висеть вечно.
func TestResourceManagerContextCancel(t *testing.T) {
	manager := worker.NewResourceManager(1, 1)
	quota := config.ResourceQuota{VRAMGB: 1}

	if err := manager.AcquireWithContext(context.Background(), quota); err != nil {
		t.Fatalf("AcquireWithContext: %v", err)
	}
	defer manager.Release(quota)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	if err := manager.AcquireWithContext(ctx, quota); err == nil {
		t.Fatal("expected context error while waiting for occupied resource")
	}
}

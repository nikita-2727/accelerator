package tests

import (
	"testing"

	"accelerator/internal/features/tasks/transport/dto"

	"github.com/go-playground/validator/v10"
)

// Валидация загрузки: без названия, даты или шаблона задача не должна создаваться.
func TestUploadRequestValidation(t *testing.T) {
	validate := validator.New()

	valid := dto.RequestUploadDTO{
		TaskName:    "Планёрка",
		Description: "Обсудили релиз",
		MeetingDate: "2026-12-09",
		PatternID:   "pattern-1",
	}
	if err := validate.Struct(valid); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}

	invalid := []dto.RequestUploadDTO{
		{Description: "x", MeetingDate: "2026-12-09", PatternID: "p"},
		{TaskName: "x", MeetingDate: "2026-12-09", PatternID: "p"},
		{TaskName: "x", Description: "x", PatternID: "p"},
		{TaskName: "x", Description: "x", MeetingDate: "2026-12-09"},
	}
	for i, req := range invalid {
		if err := validate.Struct(req); err == nil {
			t.Fatalf("invalid request %d passed validation", i)
		}
	}
}

// ID задач и групп приходят из URL и должны быть именно UUID4.
func TestUUIDPathValidation(t *testing.T) {
	validate := validator.New()

	if err := validate.Struct(dto.TaskIDRequestDTO{TaskID: "not-a-uuid"}); err == nil {
		t.Fatal("invalid task id passed validation")
	}
	if err := validate.Struct(dto.GroupIDRequestDTO{GroupID: "not-a-uuid"}); err == nil {
		t.Fatal("invalid group id passed validation")
	}
}

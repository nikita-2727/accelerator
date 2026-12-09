package tools

import "github.com/h2non/filetype"

// DetectAudioMIME определяет MIME-тип аудио по первым байтам файла.
// filetype не распознаёт часть MP3 (например, кадры 0xFFF3) и отдаёт m4a
// как audio/m4a, поэтому для реальных файлов с диктофонов добавляем ручные
// проверки. Возвращает false, если это не поддерживаемый аудиоформат.
func DetectAudioMIME(head []byte) (string, bool) {
	if len(head) == 0 {
		return "", false
	}

	if kind, err := filetype.Match(head); err == nil && filetype.IsAudio(head) {
		switch kind.MIME.Value {
		case "audio/mpeg", "audio/x-wav", "audio/ogg", "audio/aac",
			"audio/x-flac", "audio/m4a", "audio/mp4":
			return kind.MIME.Value, true
		}
	}

	// MP3 frame sync — 11 единичных бит в первых двух байтах.
	// AAC ADTS тоже начинается с 0xFF, но у него свои 0xF1/0xF9,
	// поэтому сначала отсекаем его, а остальное считаем MP3.
	if len(head) >= 2 && head[0] == 0xFF && head[1]&0xE0 == 0xE0 {
		switch head[1] {
		case 0xF1, 0xF9:
			return "audio/aac", true
		default:
			return "audio/mpeg", true
		}
	}

	return "", false
}

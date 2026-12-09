package config

import "accelerator/internal/domains"

type ResourceQuota struct {
	VRAMGB     int
	GPUPercent int
	CPUPercent int
	RAMGB      int // оперативная память
}

// Квоты подобраны под VPS с 4 ГБ VRAM.
// denoise больше не использует модель: это ffmpeg-нормализация в mono 16 кГц,
// поэтому GPU ему не нужен. summarize тоже без GPU: конспект делает opencode
// по HTTP, а не локальная LLM.
// diarize и transcribe остаются на GPU, но за счёт GPUPercent=100 идут
// последовательно, поэтому пик VRAM — максимум по стадии, а не сумма.
var StageQuotas = map[string]ResourceQuota{
	string(domains.StatusProcessingDenoise):    {VRAMGB: 0, GPUPercent: 0, CPUPercent: 20, RAMGB: 2},
	string(domains.StatusProcessingDiarize):    {VRAMGB: 3, GPUPercent: 100, CPUPercent: 35, RAMGB: 4},
	string(domains.StatusProcessingTranscribe): {VRAMGB: 3, GPUPercent: 100, CPUPercent: 20, RAMGB: 3},
	string(domains.StatusProcessingSummarize):  {VRAMGB: 0, GPUPercent: 0, CPUPercent: 10, RAMGB: 2},
}

// для примерное оценки длительности, также заполняется исходя из тестов своего железа
// сколько минут аудио орабатывается за минуту обработки
// ВАЖНО: ключи должны совпадать именно с processing-статусами, потому что
// статус-сервис ищет оценку по текущему статусу задачи, а не по pending.
var MinutesOfAudioPerMinuteOfProcessing = map[string]int{
	string(domains.StatusProcessingDenoise):    100, // ffmpeg-нормализация почти мгновенная
	string(domains.StatusProcessingDiarize):    40,
	string(domains.StatusProcessingTranscribe): 15, // faster-whisper turbo на 4 ГБ
	string(domains.StatusProcessingSummarize):  60, // внешний opencode
}

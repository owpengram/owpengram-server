package config

import (
	"strings"
	"testing"
)

func TestLoadSpeechModelsConfig(t *testing.T) {
	disableDefaultConfigFile(t)
	cfg, err := loadStrict()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.SpeechModelsFetch || cfg.SpeechModelsBaseURL != "" || cfg.SpeechModelsDir != "" {
		t.Fatalf("defaults: fetch=%v base=%q dir=%q", cfg.SpeechModelsFetch, cfg.SpeechModelsBaseURL, cfg.SpeechModelsDir)
	}

	t.Setenv("TELESRV_SPEECH_MODELS_FETCH", "false")
	t.Setenv("TELESRV_SPEECH_MODELS_BASE_URL", " https://mirror.example/tinyasr ")
	t.Setenv("TELESRV_SPEECH_MODELS_DIR", "/srv/speech-models")
	if cfg, err = loadStrict(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SpeechModelsFetch || cfg.SpeechModelsBaseURL != "https://mirror.example/tinyasr" || cfg.SpeechModelsDir != "/srv/speech-models" {
		t.Fatalf("set: fetch=%v base=%q dir=%q", cfg.SpeechModelsFetch, cfg.SpeechModelsBaseURL, cfg.SpeechModelsDir)
	}

	for _, bad := range []string{"mirror.example/tinyasr", "ftp://mirror.example", "https://user:pw@mirror.example", "https://mirror.example/?x=1"} {
		t.Setenv("TELESRV_SPEECH_MODELS_BASE_URL", bad)
		if _, err := loadStrict(); err == nil || !strings.Contains(err.Error(), "TELESRV_SPEECH_MODELS_BASE_URL") {
			t.Fatalf("base URL %q: err = %v", bad, err)
		}
	}
}

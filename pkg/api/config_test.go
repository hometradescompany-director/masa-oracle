package api

import (
	"reflect"
	"testing"
	"time"
)

const testAPIKey = "0123456789abcdef0123456789abcdef"

func TestLoadConfigDefaults(t *testing.T) {
	t.Setenv("API_KEY", testAPIKey)
	t.Setenv("API_ALLOWED_ORIGINS", "")
	t.Setenv("API_TOKEN_TTL", "")
	t.Setenv("API_MAX_REQUEST_BYTES", "")

	config, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}

	if config.APIKey != testAPIKey {
		t.Fatalf("APIKey = %q, want configured key", config.APIKey)
	}
	if config.TokenTTL != DefaultConfig.TokenTTL {
		t.Fatalf("TokenTTL = %s, want %s", config.TokenTTL, DefaultConfig.TokenTTL)
	}
	if config.MaxRequestBodyBytes != DefaultConfig.MaxRequestBodyBytes {
		t.Fatalf("MaxRequestBodyBytes = %d, want %d", config.MaxRequestBodyBytes, DefaultConfig.MaxRequestBodyBytes)
	}
	if config.AllowedOrigins != nil {
		t.Fatalf("AllowedOrigins = %#v, want nil", config.AllowedOrigins)
	}
}

func TestLoadConfigCustomValues(t *testing.T) {
	t.Setenv("API_KEY", testAPIKey)
	t.Setenv("API_ALLOWED_ORIGINS", "https://one.example, https://two.example,https://one.example")
	t.Setenv("API_TOKEN_TTL", "30m")
	t.Setenv("API_MAX_REQUEST_BYTES", "2048")

	config, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}

	if config.TokenTTL != 30*time.Minute {
		t.Fatalf("TokenTTL = %s, want 30m", config.TokenTTL)
	}
	if config.MaxRequestBodyBytes != 2048 {
		t.Fatalf("MaxRequestBodyBytes = %d, want 2048", config.MaxRequestBodyBytes)
	}
	wantOrigins := []string{"https://one.example", "https://two.example"}
	if !reflect.DeepEqual(config.AllowedOrigins, wantOrigins) {
		t.Fatalf("AllowedOrigins = %#v, want %#v", config.AllowedOrigins, wantOrigins)
	}
}

func TestLoadConfigRejectsUnsafeValues(t *testing.T) {
	tests := []struct {
		name       string
		apiKey     string
		origins    string
		tokenTTL   string
		maxRequest string
	}{
		{name: "short API key", apiKey: "too-short"},
		{name: "wildcard mixed with origins", apiKey: testAPIKey, origins: "*,https://example.com"},
		{name: "origin contains path", apiKey: testAPIKey, origins: "https://example.com/path"},
		{name: "token TTL too long", apiKey: testAPIKey, tokenTTL: "25h"},
		{name: "request body limit too large", apiKey: testAPIKey, maxRequest: "10485761"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("API_KEY", test.apiKey)
			t.Setenv("API_ALLOWED_ORIGINS", test.origins)
			t.Setenv("API_TOKEN_TTL", test.tokenTTL)
			t.Setenv("API_MAX_REQUEST_BYTES", test.maxRequest)

			if _, err := LoadConfig(); err == nil {
				t.Fatal("LoadConfig() error = nil, want validation error")
			}
		})
	}
}

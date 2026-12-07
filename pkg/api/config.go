package api

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultMaxRequestBodyBytes int64 = 1 << 20
	maxRequestBodyBytes        int64 = 10 << 20
	minimumAPIKeyLength              = 32
)

// APIConfig contains configuration settings for the API.
type APIConfig struct {
	APIKey              string
	AllowedOrigins      []string
	TokenTTL            time.Duration
	MaxRequestBodyBytes int64
}

var DefaultConfig = APIConfig{
	TokenTTL:            15 * time.Minute,
	MaxRequestBodyBytes: defaultMaxRequestBodyBytes,
}

// LoadConfig loads and validates the API configuration from environment variables.
func LoadConfig() (*APIConfig, error) {
	config := DefaultConfig
	config.APIKey = strings.TrimSpace(os.Getenv("API_KEY"))
	if len(config.APIKey) < minimumAPIKeyLength {
		return nil, fmt.Errorf("API_KEY must contain at least %d characters", minimumAPIKeyLength)
	}

	allowedOrigins, err := parseAllowedOrigins(os.Getenv("API_ALLOWED_ORIGINS"))
	if err != nil {
		return nil, err
	}
	config.AllowedOrigins = allowedOrigins

	if rawTTL := strings.TrimSpace(os.Getenv("API_TOKEN_TTL")); rawTTL != "" {
		tokenTTL, err := time.ParseDuration(rawTTL)
		if err != nil {
			return nil, fmt.Errorf("parse API_TOKEN_TTL: %w", err)
		}
		if tokenTTL <= 0 || tokenTTL > 24*time.Hour {
			return nil, fmt.Errorf("API_TOKEN_TTL must be greater than zero and no more than 24h")
		}
		config.TokenTTL = tokenTTL
	}

	if rawMaxBytes := strings.TrimSpace(os.Getenv("API_MAX_REQUEST_BYTES")); rawMaxBytes != "" {
		maxBytes, err := strconv.ParseInt(rawMaxBytes, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse API_MAX_REQUEST_BYTES: %w", err)
		}
		if maxBytes <= 0 || maxBytes > maxRequestBodyBytes {
			return nil, fmt.Errorf("API_MAX_REQUEST_BYTES must be between 1 and %d", maxRequestBodyBytes)
		}
		config.MaxRequestBodyBytes = maxBytes
	}

	return &config, nil
}

func parseAllowedOrigins(rawOrigins string) ([]string, error) {
	if strings.TrimSpace(rawOrigins) == "" {
		return nil, nil
	}

	seen := make(map[string]struct{})
	origins := make([]string, 0)
	for _, rawOrigin := range strings.Split(rawOrigins, ",") {
		origin := strings.TrimSpace(rawOrigin)
		if origin == "" {
			continue
		}
		if origin != "*" {
			parsedOrigin, err := url.Parse(origin)
			if err != nil ||
				(parsedOrigin.Scheme != "http" && parsedOrigin.Scheme != "https") ||
				parsedOrigin.Host == "" ||
				parsedOrigin.User != nil ||
				(parsedOrigin.Path != "" && parsedOrigin.Path != "/") ||
				parsedOrigin.RawQuery != "" ||
				parsedOrigin.Fragment != "" {
				return nil, fmt.Errorf("API_ALLOWED_ORIGINS contains invalid origin %q", origin)
			}
			origin = strings.TrimSuffix(origin, "/")
		}
		if _, exists := seen[origin]; exists {
			continue
		}
		seen[origin] = struct{}{}
		origins = append(origins, origin)
	}
	if _, allowsAllOrigins := seen["*"]; allowsAllOrigins && len(origins) > 1 {
		return nil, fmt.Errorf("API_ALLOWED_ORIGINS cannot combine * with explicit origins")
	}

	return origins, nil
}

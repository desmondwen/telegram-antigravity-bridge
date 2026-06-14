package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	TelegramToken     string
	AllowedChatIDs    []int64
	AllowedUserIDs    []int64
	StorePath         string
	DefaultLanguage   string
	Debug             bool
	Antigravity       AntigravityConfig
}

type AntigravityConfig struct {
	BinaryPath        string
	WorkspaceRoot     string
	Provider          string // "cli" or "api"
	ProjectID         string
	PermissionMode    string
	DefaultModel      string
}

func Load(path string) (*Config, error) {
	_ = godotenv.Load(path)

	cfg := &Config{
		TelegramToken:   os.Getenv("TELEGRAM_BOT_TOKEN"),
		StorePath:       getEnv("STORE_PATH", "data/bridge.db"),
		DefaultLanguage: getEnv("BRIDGE_LANGUAGE", "auto"),
		Debug:           getEnv("BRIDGE_DEBUG", "false") == "true",
		Antigravity: AntigravityConfig{
			BinaryPath:     getEnv("ANTIGRAVITY_BINARY_PATH", "antigravity"),
			WorkspaceRoot:  getEnv("ANTIGRAVITY_WORKSPACE_ROOT", ""),
			Provider:       getEnv("ANTIGRAVITY_PROVIDER", "cli"),
			ProjectID:      os.Getenv("ANTIGRAVITY_PROJECT_ID"),
			PermissionMode: getEnv("ANTIGRAVITY_PERMISSION_MODE", "default"),
			DefaultModel:   os.Getenv("ANTIGRAVITY_DEFAULT_MODEL"),
		},
	}

	if cfg.TelegramToken == "" {
		return nil, fmt.Errorf("TELEGRAM_BOT_TOKEN is required")
	}

	cfg.AllowedChatIDs = parseInt64List(os.Getenv("ALLOWED_CHAT_IDS"))
	cfg.AllowedUserIDs = parseInt64List(os.Getenv("ALLOWED_USER_IDS"))

	return cfg, nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func parseInt64List(s string) []int64 {
	var result []int64
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if v, err := strconv.ParseInt(part, 10, 64); err == nil {
			result = append(result, v)
		}
	}
	return result
}

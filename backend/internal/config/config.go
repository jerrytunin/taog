package config

import (
	"os"
	"strconv"
)

// Config holds runtime settings loaded from environment variables.
type Config struct {
	QuarantineDir   string
	WebhookURL      string
	Addr            string
	DBPath          string
	ThumbDir        string
	MountRoot       string
	CORSOrigin      string
	ScanConcurrency int
}

// Load reads configuration from environment variables with homelab-ready defaults.
func Load() Config {
	return Config{
		QuarantineDir:   envOrDefault("TAOG_QUARANTINE_DIR", "./data/quarantine"),
		WebhookURL:      os.Getenv("TAOG_WEBHOOK_URL"),
		Addr:            envOrDefault("TAOG_ADDR", ":8115"),
		DBPath:          envOrDefault("TAOG_DB_PATH", "./data/taog.db"),
		ThumbDir:        envOrDefault("TAOG_THUMB_DIR", "./data/thumbs"),
		MountRoot:       envOrDefault("TAOG_MOUNT_ROOT", "/mnt"),
		CORSOrigin:      envOrDefault("TAOG_CORS_ORIGIN", "*"),
		ScanConcurrency: envIntOrDefault("TAOG_SCAN_CONCURRENCY", 4),
	}
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envIntOrDefault(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return fallback
	}
	return n
}

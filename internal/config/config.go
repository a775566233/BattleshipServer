package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"strconv"
	"strings"

	"BattleshipServer/internal/models"
)

type Config struct {
	Port             int                `json:"port"`
	DBDriver         string             `json:"dbDriver"` // sqlite | mysql | postgres
	DBDsn            string             `json:"dbDsn"`
	JWTSecret        string             `json:"jwtSecret"`
	DefaultAdminUser string             `json:"defaultAdminUser"`
	DefaultAdminPass string             `json:"defaultAdminPass"`
	DefaultMaxSlots  int                `json:"defaultMaxSlots"`
	CORSOrigins      []string           `json:"corsOrigins"`
	Email            models.EmailConfig `json:"email"`
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func Load(path string) (*Config, error) {
	cfg := &Config{
		Port:             8080,
		DBDriver:         "sqlite",
		DBDsn:            "./data/battleship.db",
		JWTSecret:        randomHex(32),
		DefaultAdminUser: "admin",
		DefaultAdminPass: "admin123",
		DefaultMaxSlots:  5,
		CORSOrigins:      []string{"*"},
		Email:            models.DefaultEmailConfig(),
	}

	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, cfg); err != nil {
			return nil, err
		}
	} else if os.IsNotExist(err) {
		// Auto-generate config.json on first run so JWT secret stays stable across restarts
		if b, mErr := json.MarshalIndent(cfg, "", "  "); mErr == nil {
			_ = os.WriteFile(path, b, 0644)
		}
	}

	// Environment variable overrides
	if v := os.Getenv("SERVER_PORT"); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p > 0 {
			cfg.Port = p
		}
	}
	if v := os.Getenv("DB_DRIVER"); v != "" {
		cfg.DBDriver = strings.ToLower(strings.TrimSpace(v))
	}
	if v := os.Getenv("DB_DSN"); v != "" {
		cfg.DBDsn = v
	}
	if v := os.Getenv("JWT_SECRET"); v != "" {
		cfg.JWTSecret = v
	}
	if v := os.Getenv("ADMIN_USER"); v != "" {
		cfg.DefaultAdminUser = v
	}
	if v := os.Getenv("ADMIN_PASS"); v != "" {
		cfg.DefaultAdminPass = v
	}
	if v := os.Getenv("DEFAULT_MAX_SLOTS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			cfg.DefaultMaxSlots = n
		}
	}
	if v := os.Getenv("SMTP_ENABLED"); v != "" {
		cfg.Email.Enabled = strings.EqualFold(v, "true") || v == "1"
	}
	if v := os.Getenv("SMTP_HOST"); v != "" {
		cfg.Email.SMTPHost = strings.TrimSpace(v)
	}
	if v := os.Getenv("SMTP_PORT"); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p > 0 {
			cfg.Email.SMTPPort = p
		}
	}
	if v := os.Getenv("SMTP_USER"); v != "" {
		cfg.Email.SMTPUser = strings.TrimSpace(v)
	}
	if v := os.Getenv("SMTP_PASS"); v != "" {
		cfg.Email.SMTPPass = v
	}
	if v := os.Getenv("SMTP_FROM_NAME"); v != "" {
		cfg.Email.FromName = strings.TrimSpace(v)
	}
	if v := os.Getenv("SMTP_FROM_EMAIL"); v != "" {
		cfg.Email.FromEmail = strings.TrimSpace(v)
	}
	if v := os.Getenv("SMTP_USE_SSL"); v != "" {
		cfg.Email.UseSSL = strings.EqualFold(v, "true") || v == "1"
	}
	if v := os.Getenv("EMAIL_DEV_ECHO"); v != "" {
		cfg.Email.DevEchoCode = strings.EqualFold(v, "true") || v == "1"
	}

	cfg.Email = cfg.Email.Normalize()

	cfg.DBDriver = strings.ToLower(strings.TrimSpace(cfg.DBDriver))
	if cfg.DBDriver == "postgresql" || cfg.DBDriver == "pg" {
		cfg.DBDriver = "postgres"
	}
	if cfg.DBDriver == "" {
		cfg.DBDriver = "sqlite"
	}
	if cfg.DefaultMaxSlots < 0 {
		cfg.DefaultMaxSlots = 5
	}
	return cfg, nil
}

// Save atomically persists the current configuration back to config.json so Web Admin edits
// and the on-disk config file stay strictly synchronized.
func Save(path string, cfg *Config) error {
	if strings.TrimSpace(path) == "" {
		path = "config.json"
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return os.WriteFile(path, b, 0644)
	}
	return nil
}

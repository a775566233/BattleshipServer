package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Port             int      `json:"port"`
	DBDriver         string   `json:"dbDriver"` // sqlite | mysql | postgres
	DBDsn            string   `json:"dbDsn"`
	JWTSecret        string   `json:"jwtSecret"`
	DefaultAdminUser string   `json:"defaultAdminUser"`
	DefaultAdminPass string   `json:"defaultAdminPass"`
	DefaultMaxSlots  int      `json:"defaultMaxSlots"`
	CORSOrigins      []string `json:"corsOrigins"`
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

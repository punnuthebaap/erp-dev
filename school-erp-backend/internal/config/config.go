package config

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	App     App
	DB      DB
	Redis   Redis
	JWT     JWT
	Storage Storage
	Sec     Security
}

type App struct {
	Env      string
	Port     string
	Name     string
	LogLevel string
}

type DB struct {
	URL      string
	MaxConns int32
	MinConns int32
}

type Redis struct {
	URL string
}

type JWT struct {
	PrivateKeyPath string
	PublicKeyPath  string
	AccessTTL      time.Duration
	RefreshTTL     time.Duration
	Issuer         string
}

type Storage struct {
	Endpoint     string
	Region       string
	Bucket       string
	AccessKey    string
	SecretKey    string
	UsePathStyle bool
	PresignTTL   time.Duration
}

type Security struct {
	LoginMaxAttempts int
	LoginLockout     time.Duration
}

// Load reads .env when present (local only) and then the process environment.
// Every value that differs between Stage D / P / S lives here and nowhere else —
// that is what makes the AWS migration a config change rather than a code change.
func Load() (*Config, error) {
	_ = godotenv.Load()

	c := &Config{
		App: App{
			Env:      env("APP_ENV", "development"),
			Port:     env("APP_PORT", "8080"),
			Name:     env("APP_NAME", "school-erp"),
			LogLevel: env("LOG_LEVEL", "info"),
		},
		DB: DB{
			URL:      env("DATABASE_URL", ""),
			MaxConns: int32(envInt("DB_MAX_CONNS", 20)),
			MinConns: int32(envInt("DB_MIN_CONNS", 2)),
		},
		Redis: Redis{URL: env("REDIS_URL", "redis://localhost:6379/0")},
		JWT: JWT{
			PrivateKeyPath: env("JWT_PRIVATE_KEY_PATH", "./secrets/jwt_private.pem"),
			PublicKeyPath:  env("JWT_PUBLIC_KEY_PATH", "./secrets/jwt_public.pem"),
			AccessTTL:      envDur("JWT_ACCESS_TTL", 15*time.Minute),
			RefreshTTL:     envDur("JWT_REFRESH_TTL", 720*time.Hour),
			Issuer:         env("JWT_ISSUER", "school-erp"),
		},
		Storage: Storage{
			Endpoint:     env("S3_ENDPOINT", ""),
			Region:       env("S3_REGION", "auto"),
			Bucket:       env("S3_BUCKET", ""),
			AccessKey:    env("S3_ACCESS_KEY_ID", ""),
			SecretKey:    env("S3_SECRET_ACCESS_KEY", ""),
			UsePathStyle: env("S3_USE_PATH_STYLE", "true") == "true",
			PresignTTL:   envDur("S3_PRESIGN_TTL", 15*time.Minute),
		},
		Sec: Security{
			LoginMaxAttempts: envInt("LOGIN_MAX_ATTEMPTS", 5),
			LoginLockout:     envDur("LOGIN_LOCKOUT", 15*time.Minute),
		},
	}

	if c.DB.URL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	return c, nil
}

func (a App) IsProd() bool { return a.Env == "production" }

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envDur(k string, def time.Duration) time.Duration {
	if v := os.Getenv(k); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

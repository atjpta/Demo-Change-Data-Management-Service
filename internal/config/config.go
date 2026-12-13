package config

import (
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/joho/godotenv"
)

type Config struct {
	AppEnv   string `env:"APP_ENV" envDefault:"development"` // development | production
	HTTPPort int    `env:"HTTP_PORT" envDefault:"8080"`

	DBHost     string `env:"DB_HOST" envDefault:"localhost"`
	DBPort     int    `env:"DB_PORT" envDefault:"5432"`
	DBUser     string `env:"DB_USER,required"`
	DBPassword string `env:"DB_PASSWORD,required"`
	DBName     string `env:"DB_NAME,required"`

	DBAutoMigrate bool `env:"DB_AUTO_MIGRATE" envDefault:"false"`

	// Upload Excel
	UploadMaxMB   int    `env:"UPLOAD_MAX_MB" envDefault:"20"`
	UploadMaxRows int    `env:"UPLOAD_MAX_ROWS" envDefault:"200000"`
	UploadDir     string `env:"UPLOAD_DIR" envDefault:"data/uploads"`

	// Cron job: fetch products from Vietful (FETCH_INTERVAL=0 to off)
	FetchInterval       time.Duration `env:"FETCH_INTERVAL" envDefault:"0"`
	FetchPageSize       int           `env:"FETCH_PAGE_SIZE" envDefault:"100"`
	VietfulBaseURL      string        `env:"VIETFUL_BASE_URL" envDefault:"http://localhost:9090"`
	VietfulAuthURL      string        `env:"VIETFUL_AUTH_URL" envDefault:"http://localhost:9090"`
	VietfulRealm        string        `env:"VIETFUL_REALM" envDefault:"aad"`
	VietfulClientID     string        `env:"VIETFUL_CLIENT_ID"`
	VietfulClientSecret string        `env:"VIETFUL_CLIENT_SECRET"`
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	var config Config
	if err := env.Parse(&config); err != nil {
		return nil, err
	}
	return &config, nil
}

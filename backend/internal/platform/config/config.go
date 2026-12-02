// Package config carga la configuración del proceso desde variables de entorno.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"time"
)

const (
	defaultHTTPAddr        = ":8080"
	defaultLogLevel        = slog.LevelInfo
	defaultShutdownTimeout = 10 * time.Second
)

// Config contiene la configuración validada del proceso API.
// DatabaseURL incluye credenciales: nunca debe loguearse.
type Config struct {
	HTTPAddr        string
	DatabaseURL     string
	LogLevel        slog.Level
	ShutdownTimeout time.Duration
}

// Load construye la configuración a partir de getenv.
// Recibe la función en lugar de leer os.Getenv directamente para poder testearla
// sin modificar el entorno global. Devuelve todos los errores juntos para que
// una configuración inválida se corrija en un solo intento.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		HTTPAddr:        defaultHTTPAddr,
		DatabaseURL:     getenv("DATABASE_URL"),
		LogLevel:        defaultLogLevel,
		ShutdownTimeout: defaultShutdownTimeout,
	}

	var errs []error

	if v := getenv("HTTP_ADDR"); v != "" {
		cfg.HTTPAddr = v
	}

	if cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}

	if v := getenv("LOG_LEVEL"); v != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(v)); err != nil {
			errs = append(errs, fmt.Errorf("LOG_LEVEL %q is invalid: use debug, info, warn or error", v))
		}
	}

	if v := getenv("SHUTDOWN_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("SHUTDOWN_TIMEOUT %q is not a valid duration (example: 10s)", v))
		case d <= 0:
			errs = append(errs, fmt.Errorf("SHUTDOWN_TIMEOUT must be positive, got %s", d))
		default:
			cfg.ShutdownTimeout = d
		}
	}

	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return cfg, nil
}

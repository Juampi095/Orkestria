// Package config carga la configuración del proceso desde variables de entorno.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

const (
	defaultHTTPAddr        = ":8080"
	defaultLogLevel        = slog.LevelInfo
	defaultShutdownTimeout = 10 * time.Second
	// Duración de cada token y tope de la sesión desde el login (ADR-013).
	defaultTokenTTL   = 30 * time.Minute
	defaultMaxSession = 8 * time.Hour
	// Workers del motor en este proceso (spec §5.4). 0 los apaga (decisión
	// D1). El pool del API crece para cubrirlos (cmd/api, poolSize); el tope
	// acota cuántas conexiones abre un solo proceso contra PostgreSQL, que
	// por defecto acepta 100 en total.
	defaultWorkerConcurrency = 2
	maxWorkerConcurrency     = 8
	defaultGeminiModel       = "gemini-3.5-flash-lite"
)

// Valores de AI_PROVIDER.
const (
	AIProviderMock   = "mock"
	AIProviderGemini = "gemini"
)

// Base es lo que necesita cualquier proceso que habla con la base: el API y
// también los comandos migrate y bootstrap, que no deben exigir secretos que
// no usan (como la clave de firma de tokens).
// DatabaseURL incluye credenciales: nunca debe loguearse.
type Base struct {
	DatabaseURL string
	LogLevel    slog.Level
}

// Config contiene la configuración validada del proceso API.
// JWTSigningKey y GeminiAPIKey son secretas: nunca deben loguearse.
type Config struct {
	Base
	HTTPAddr        string
	ShutdownTimeout time.Duration
	JWTSigningKey   []byte
	TokenTTL        time.Duration
	MaxSession      time.Duration
	// WorkerConcurrency es la cantidad de workers del motor; 0 = ninguno.
	WorkerConcurrency int
	// HTTPEgressAllowedCIDRs son excepciones a la protección SSRF de los
	// action.http (ADR-010): rangos privados a los que sí se puede llamar,
	// por ejemplo un servicio de prueba en la red de Docker Compose. Vacío
	// por defecto; no abre puertos.
	HTTPEgressAllowedCIDRs []netip.Prefix
	// AIProvider es quién responde los nodos de IA. Por defecto, el simulado:
	// usar un modelo real, que recibe los datos de los workflows, tiene que
	// ser una decisión explícita (ADR-009).
	AIProvider string
	// GeminiAPIKey y GeminiModel solo se usan con AIProviderGemini.
	GeminiAPIKey string
	GeminiModel  string
}

// LoadBase construye la configuración común a partir de getenv.
// Recibe la función en lugar de leer os.Getenv directamente para poder testearla
// sin modificar el entorno global. Devuelve todos los errores juntos para que
// una configuración inválida se corrija en un solo intento.
func LoadBase(getenv func(string) string) (Base, error) {
	var errs []error
	base := loadBase(getenv, &errs)
	if len(errs) > 0 {
		return Base{}, errors.Join(errs...)
	}
	return base, nil
}

// Load construye la configuración del API a partir de getenv.
func Load(getenv func(string) string) (Config, error) {
	var errs []error
	cfg := Config{
		Base:            loadBase(getenv, &errs),
		HTTPAddr:        defaultHTTPAddr,
		ShutdownTimeout: positiveDuration(getenv, "SHUTDOWN_TIMEOUT", defaultShutdownTimeout, &errs),
		JWTSigningKey:   []byte(getenv("JWT_SIGNING_KEY")),
		TokenTTL:        positiveDuration(getenv, "AUTH_TOKEN_TTL", defaultTokenTTL, &errs),
		MaxSession:      positiveDuration(getenv, "AUTH_MAX_SESSION", defaultMaxSession, &errs),
		WorkerConcurrency: intInRange(getenv, "WORKER_CONCURRENCY",
			defaultWorkerConcurrency, 0, maxWorkerConcurrency, &errs),
		HTTPEgressAllowedCIDRs: cidrList(getenv, "HTTP_EGRESS_ALLOWED_CIDRS", &errs),
	}
	if v := getenv("HTTP_ADDR"); v != "" {
		cfg.HTTPAddr = v
	}
	loadAI(getenv, &cfg, &errs)
	// El largo mínimo lo valida security.NewTokenSigner al arrancar.
	if len(cfg.JWTSigningKey) == 0 {
		errs = append(errs, errors.New("JWT_SIGNING_KEY is required (at least 32 random bytes, e.g. openssl rand -base64 48)"))
	}
	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return cfg, nil
}

// loadAI lee qué proveedor de IA usar. Los errores no citan la credencial.
func loadAI(getenv func(string) string, cfg *Config, errs *[]error) {
	cfg.AIProvider = AIProviderMock
	if v := getenv("AI_PROVIDER"); v != "" {
		cfg.AIProvider = v
	}
	switch cfg.AIProvider {
	case AIProviderMock:
	case AIProviderGemini:
		cfg.GeminiAPIKey = strings.TrimSpace(getenv("GEMINI_API_KEY"))
		if cfg.GeminiAPIKey == "" {
			*errs = append(*errs, errors.New("GEMINI_API_KEY is required when AI_PROVIDER is gemini"))
		}
		cfg.GeminiModel = defaultGeminiModel
		if v := getenv("GEMINI_MODEL"); v != "" {
			cfg.GeminiModel = v
		}
	default:
		*errs = append(*errs, fmt.Errorf("AI_PROVIDER %q is invalid: use mock or gemini", cfg.AIProvider))
	}
}

func loadBase(getenv func(string) string, errs *[]error) Base {
	base := Base{DatabaseURL: getenv("DATABASE_URL"), LogLevel: defaultLogLevel}
	if base.DatabaseURL == "" {
		*errs = append(*errs, errors.New("DATABASE_URL is required"))
	}
	if v := getenv("LOG_LEVEL"); v != "" {
		if err := base.LogLevel.UnmarshalText([]byte(v)); err != nil {
			*errs = append(*errs, fmt.Errorf("LOG_LEVEL %q is invalid: use debug, info, warn or error", v))
		}
	}
	return base
}

// positiveDuration lee una duración opcional; si falta devuelve def.
func positiveDuration(getenv func(string) string, name string, def time.Duration, errs *[]error) time.Duration {
	v := getenv(name)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	switch {
	case err != nil:
		*errs = append(*errs, fmt.Errorf("%s %q is not a valid duration (example: 10s)", name, v))
	case d <= 0:
		*errs = append(*errs, fmt.Errorf("%s must be positive, got %s", name, d))
	default:
		return d
	}
	return def
}

// intInRange lee un entero opcional dentro de [lo, hi]; si falta devuelve def.
func intInRange(getenv func(string) string, name string, def, lo, hi int, errs *[]error) int {
	v := getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		*errs = append(*errs, fmt.Errorf("%s must be an integer between %d and %d, got %q", name, lo, hi, v))
		return def
	}
	return n
}

// cidrList lee una lista opcional de rangos CIDR separados por comas. Cada
// rango se normaliza a su red (10.1.2.3/8 queda 10.0.0.0/8). Un rango /0
// abarca todas las direcciones: como excepción a la protección SSRF la
// apagaría entera, así que se rechaza en vez de tomarse como un descuido.
func cidrList(getenv func(string) string, name string, errs *[]error) []netip.Prefix {
	v := getenv(name)
	if strings.TrimSpace(v) == "" {
		return nil
	}
	var prefixes []netip.Prefix
	for item := range strings.SplitSeq(v, ",") {
		item = strings.TrimSpace(item)
		p, err := netip.ParsePrefix(item)
		switch {
		case err != nil:
			*errs = append(*errs, fmt.Errorf("%s: %q is not a CIDR range (example: 172.16.0.0/12)", name, item))
		case p.Bits() == 0:
			*errs = append(*errs, fmt.Errorf("%s: %q would allow every address; list only the ranges you need", name, item))
		default:
			prefixes = append(prefixes, p.Masked())
		}
	}
	return prefixes
}

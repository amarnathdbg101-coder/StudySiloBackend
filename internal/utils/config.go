package utils

import (
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/amarnathdbg101-coder/gox/envx"
)

type Config struct {
	Port           string
	Env            string
	HTTPNetwork    string
	DBURL          string
	RedisURL       string
	JwtSecret      string
	AllowedOrigins string
	TrustedProxies []string
	Bucket         string
	AccessKey      string
	SecretKey      string
	Endpoint       string
	PublicURL      string
	GeminiAPIKeys  []string
	OpenAIAPIKeys  []string
	ClaudeAPIKeys  []string
	SerperAPIKey    string
	SerperAPIKeys   []string
	GoogleClientIDs []string
}

var (
	configOnce   sync.Once
	cachedConfig Config
)

func parseCommaList(raw string) []string {
	if raw == "" {
		return []string{}
	}
	parts := []string{}
	for _, p := range strings.Split(raw, ",") {
		clean := strings.TrimSpace(p)
		if clean != "" {
			parts = append(parts, clean)
		}
	}
	return parts
}

func validateProductionConfig(env, dbURL, jwtSecret, allowedOrigins string) error {
	if !strings.EqualFold(strings.TrimSpace(env), "production") {
		return nil
	}

	if strings.TrimSpace(dbURL) == "" {
		return fmt.Errorf("DATABASE_URL is required when ENV=production")
	}
	trimmedJWTSecret := strings.TrimSpace(jwtSecret)
	if len(trimmedJWTSecret) < 32 ||
		trimmedJWTSecret == "default-dev-secret-key-change-in-production-32chars" ||
		trimmedJWTSecret == "super-secret-jwt-token-key-change-in-production-32chars" {
		return fmt.Errorf("JWT_SECRET must be a non-default secret of at least 32 characters when ENV=production")
	}

	origins := parseCommaList(allowedOrigins)
	if len(origins) == 0 {
		return fmt.Errorf("ALLOWED_ORIGINS must include at least one explicit origin when ENV=production")
	}
	for _, o := range origins {
		if o == "*" {
			return fmt.Errorf("ALLOWED_ORIGINS cannot contain wildcard '*' when ENV=production")
		}
	}

	return nil
}

// MustLoad loads environment variables from .env or environment with safe production defaults
func MustLoad() Config {
	configOnce.Do(func() {
		// Load .env file only in local development (ignore error if file not found)
		_ = envx.LoadFile()

		port := envx.Get("PORT", "8080")
		env := envx.Get("ENV", "development")

		dbURL := envx.Get("DATABASE_URL", "")
		jwtSecret := envx.Get("JWT_SECRET", "")
		allowedOrigins := envx.Get("ALLOWED_ORIGINS", "*")

		if dbURL == "" {
			log.Println("WARNING: DATABASE_URL not set in environment or .env. Using fallback local connection.")
			dbURL = "postgres://postgres:postgres@localhost:5432/myproject?sslmode=disable"
		}

		if jwtSecret == "" {
			log.Println("WARNING: JWT_SECRET not set. Using default development secret.")
			jwtSecret = "default-dev-secret-key-change-in-production-32chars"
		}

		redisURL := envx.Get("REDIS_URL", "redis://localhost:6379/0")

		cachedConfig = Config{
			Port:            port,
			Env:             env,
			HTTPNetwork:     envx.Get("HTTP_NETWORK", "tcp4"),
			DBURL:           dbURL,
			RedisURL:        redisURL,
			JwtSecret:       jwtSecret,
			AllowedOrigins:  allowedOrigins,
			TrustedProxies:  envx.Get[[]string]("TRUSTED_PROXIES", nil),
			Bucket:          envx.Get("R2_BUCKET", ""),
			AccessKey:       envx.Get("R2_ACCESS_KEY", ""),
			SecretKey:       envx.Get("R2_SECRET_KEY", ""),
			Endpoint:        envx.Get("R2_ENDPOINT", ""),
			PublicURL:       envx.Get("R2_PUBLIC_URL", ""),
			GeminiAPIKeys:   getEnvListFallback("GEMINI_API_KEYS", "GEMINI_API_KEY"),
			OpenAIAPIKeys:   getEnvListFallback("OPENAI_API_KEYS", "OPENAI_API_KEY"),
			ClaudeAPIKeys:   getEnvListFallback("CLAUDE_API_KEYS", "CLAUDE_API_KEY"),
			SerperAPIKey:    strings.TrimSpace(envx.Get("SERPER_API_KEY", "")),
			SerperAPIKeys:   getEnvListFallback("SERPER_API_KEYS", "SERPER_API_KEY"),
			GoogleClientIDs: getEnvListFallback("GOOGLE_CLIENT_IDS", "GOOGLE_CLIENT_ID"),
		}
	})

	return cachedConfig
}

// MustLoadAPI applies web-server-specific production requirements after loading shared configuration.
func MustLoadAPI() Config {
	cfg := MustLoad()
	if err := validateProductionConfig(cfg.Env, envx.Get("DATABASE_URL", ""), envx.Get("JWT_SECRET", ""), envx.Get("ALLOWED_ORIGINS", "")); err != nil {
		log.Fatal(err)
	}
	return cfg
}

func getEnvListFallback(primary, fallback string) []string {
	if list := envx.Get[[]string](primary, nil); len(list) > 0 {
		return list
	}
	return envx.Get[[]string](fallback, nil)
}

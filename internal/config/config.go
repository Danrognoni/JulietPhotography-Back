package config

import (
	"encoding/base64"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

const defaultDevJWTSecret = "5367566B59703373367639792F423F4528482B4D6251655468576D5A71347437"

type Config struct {
	Port           string
	DatabaseURL    string
	UploadDir      string
	MaxUploadBytes int64

	JWTSecret     string
	JWTKeyBytes   []byte
	JWTExpiration time.Duration

	AllowedOrigins []string

	AdminEmail      string
	AdminPassword   string
	AdminForceReset bool

	CloudinaryCloudName string
	CloudinaryAPIKey    string
	CloudinaryAPISecret string

	MPAccessToken     string
	MPPublicKey       string
	MPCollectorID     string
	MPWebhookSecret   string
	FrontendURL       string
	MPBackURLSuccess  string
	MPBackURLFailure  string
	MPBackURLPending  string
	MPNotificationURL string

	BrevoAPIKey string
	BrevoAPIURL string
	MailTo      string
}

func Load() *Config {
	_ = godotenv.Load()

	port := getEnv("PORT", "8080")
	frontendURL := strings.TrimRight(getEnv("FRONTEND_URL", "https://juli-fotografia-front.vercel.app"), "/")

	jwtSecret := strings.TrimSpace(os.Getenv("APP_JWT_SECRET"))
	if jwtSecret == "" {
		jwtSecret = defaultDevJWTSecret
		slog.Warn("APP_JWT_SECRET is not set; using fallback secret — set APP_JWT_SECRET in production")
	}

	jwtExpMs := int64(86400000)
	if raw := strings.TrimSpace(os.Getenv("APP_JWT_EXPIRATION_MS")); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			jwtExpMs = parsed
		}
	}

	originsRaw := getEnv(
		"APP_CORS_ALLOWED_ORIGINS",
		"http://localhost:*,http://127.0.0.1:*,https://localhost:*,https://127.0.0.1:*,https://*.workers.dev,https://*.julietamarateo.workers.dev,https://*.vercel.app,https://juli-fotografia-front-oafx.vercel.app,https://juli-fotografia-front.vercel.app",
	)
	var origins []string
	for _, o := range strings.Split(originsRaw, ",") {
		if trimmed := strings.TrimSpace(o); trimmed != "" {
			origins = append(origins, trimmed)
		}
	}

	dbURL := resolveDatabaseURL()

	cfg := &Config{
		Port:           port,
		DatabaseURL:    dbURL,
		UploadDir:      getEnv("APP_UPLOAD_DIR", "uploads"),
		MaxUploadBytes: 15 << 20, // 15 MB

		JWTSecret:     jwtSecret,
		JWTKeyBytes:   DecodeJWTKey(jwtSecret),
		JWTExpiration: time.Duration(jwtExpMs) * time.Millisecond,

		AllowedOrigins: origins,

		AdminEmail:      strings.ToLower(strings.TrimSpace(getEnv("ADMIN_EMAIL", "julietamarateo4@gmail.com"))),
		AdminPassword:   getEnv("ADMIN_PASSWORD", "12345678"),
		AdminForceReset: strings.EqualFold(os.Getenv("ADMIN_FORCE_RESET"), "true"),

		CloudinaryCloudName: strings.TrimSpace(os.Getenv("CLOUDINARY_CLOUD_NAME")),
		CloudinaryAPIKey:    strings.TrimSpace(os.Getenv("CLOUDINARY_API_KEY")),
		CloudinaryAPISecret: strings.TrimSpace(os.Getenv("CLOUDINARY_API_SECRET")),

		MPAccessToken:     strings.TrimSpace(os.Getenv("MERCADOPAGO_ACCESS_TOKEN")),
		MPPublicKey:       strings.TrimSpace(os.Getenv("MERCADOPAGO_PUBLIC_KEY")),
		MPCollectorID:     strings.TrimSpace(getEnv("MERCADOPAGO_COLLECTOR_ID", "3666810022")),
		MPWebhookSecret:   strings.TrimSpace(os.Getenv("MP_WEBHOOK_SECRET")),
		FrontendURL:       frontendURL,
		MPBackURLSuccess:  getEnv("MP_BACK_URL_SUCCESS", frontendURL+"/?status=approved"),
		MPBackURLFailure:  getEnv("MP_BACK_URL_FAILURE", frontendURL+"/?status=rejected"),
		MPBackURLPending:  getEnv("MP_BACK_URL_PENDING", frontendURL+"/?status=pending"),
		MPNotificationURL: getEnv("MP_NOTIFICATION_URL", "https://julietphotograph-back.onrender.com/api/mercadopago/webhook"),

		BrevoAPIKey: strings.TrimSpace(os.Getenv("BREVO_API_KEY")),
		BrevoAPIURL: getEnv("BREVO_API_URL", "https://api.brevo.com/v3/smtp/email"),
		MailTo:      getEnv("MAIL_TO", "julietamarateo4@gmail.com"),
	}

	if cfg.MPAccessToken == "" {
		slog.Warn("MERCADOPAGO_ACCESS_TOKEN is not set; Mercado Pago checkout preferences will fail until configured")
	}

	return cfg
}

// DecodeJWTKey matches JJWT's exact secret decoding: try Base64 first, fall back to UTF-8 bytes.
func DecodeJWTKey(secret string) []byte {
	if decoded, err := base64.StdEncoding.DecodeString(secret); err == nil && len(decoded) >= 32 {
		return decoded
	}
	return []byte(secret)
}

func (c *Config) IsCloudinaryConfigured() bool {
	return c.CloudinaryCloudName != "" && c.CloudinaryAPIKey != "" && c.CloudinaryAPISecret != ""
}

// resolveDatabaseURL supports standard DATABASE_URL as well as legacy Spring Boot
// SPRING_DATASOURCE_URL (including jdbc:postgresql://...) + USERNAME/PASSWORD env vars.
func resolveDatabaseURL() string {
	if raw := strings.TrimSpace(os.Getenv("DATABASE_URL")); raw != "" {
		return normalizePostgresURL(raw, "", "")
	}
	springURL := strings.TrimSpace(os.Getenv("SPRING_DATASOURCE_URL"))
	springUser := strings.TrimSpace(os.Getenv("SPRING_DATASOURCE_USERNAME"))
	springPass := strings.TrimSpace(os.Getenv("SPRING_DATASOURCE_PASSWORD"))
	if springURL != "" {
		return normalizePostgresURL(springURL, springUser, springPass)
	}
	return "postgres://postgres:postgres@localhost:5432/julietphotography?sslmode=disable"
}

func normalizePostgresURL(raw, user, pass string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "jdbc:")
	if strings.HasPrefix(trimmed, "postgresql://") || strings.HasPrefix(trimmed, "postgres://") {
		parsed, err := url.Parse(trimmed)
		if err == nil {
			if parsed.User == nil && user != "" {
				parsed.User = url.UserPassword(user, pass)
			}
			return parsed.String()
		}
	}
	return trimmed
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

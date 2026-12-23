package config

import (
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type AppMode string

const (
	ModeOffline AppMode = "offline"
	ModeWeb     AppMode = "web"
)

// Config holds all runtime settings shared across Offline Windows and Cloud Web modes.
type Config struct {
	AppMode            AppMode
	HTTPAddr           string
	CORSAllowedOrigins []string
	DatabaseURL        string
	AutoMigrate        bool
	SessionTTL         time.Duration
	CookieSecure       bool

	StorageDriver      string
	StorageLocalDir    string
	StorageGCSBucket   string
	StorageGCSPrefix   string
	StorageGCSEndpoint string
	StorageEncKey      []byte

	WebDistDir string

	LLMProvider string
	LLMBaseURL  string
	LLMModel    string
	LLMAPIKey   string

	TallyDefaultURL string
	JavaBin         string
	FVUJarPath      string

	SMTPHost string
	SMTPPort int
	SMTPUser string
	SMTPPass string
	SMTPFrom string
}

// Load reads environment variables into a validated Config.
func Load() (Config, error) {
	mode := AppMode(strings.ToLower(getEnv("APP_MODE", "offline")))
	if mode != ModeOffline && mode != ModeWeb {
		return Config{}, fmt.Errorf("invalid APP_MODE %q: must be offline or web", mode)
	}

	ttlHours, err := strconv.Atoi(getEnv("SESSION_TTL_HOURS", "24"))
	if err != nil || ttlHours <= 0 {
		return Config{}, fmt.Errorf("invalid SESSION_TTL_HOURS")
	}

	smtpPort, err := strconv.Atoi(getEnv("SMTP_PORT", "587"))
	if err != nil {
		return Config{}, fmt.Errorf("invalid SMTP_PORT")
	}

	encKeyB64 := getEnv("STORAGE_ENC_KEY_B64", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	encKey, err := base64.StdEncoding.DecodeString(encKeyB64)
	if err != nil || len(encKey) != 32 {
		return Config{}, fmt.Errorf("STORAGE_ENC_KEY_B64 must decode to exactly 32 bytes (AES-256)")
	}

	dbURL := getEnv("DATABASE_URL", "postgres://ca_app:ca_dev_password@127.0.0.1:5432/ca_compliance?sslmode=disable")
	origins := splitCSV(getEnv("CORS_ALLOWED_ORIGINS", "http://localhost:5173,tauri://localhost"))

	llmProvider := strings.ToLower(getEnv("LLM_PROVIDER", "mock"))
	switch llmProvider {
	case "mock", "openai", "vllm", "disabled":
	case "off", "none":
		llmProvider = "disabled"
	default:
		return Config{}, fmt.Errorf("invalid LLM_PROVIDER %q: must be mock, disabled, openai, or vllm", llmProvider)
	}

	return Config{
		AppMode:            mode,
		HTTPAddr:           getEnv("HTTP_ADDR", "127.0.0.1:8080"),
		CORSAllowedOrigins: origins,
		DatabaseURL:        dbURL,
		AutoMigrate:        strings.EqualFold(getEnv("AUTO_MIGRATE", "true"), "true"),
		SessionTTL:         time.Duration(ttlHours) * time.Hour,
		CookieSecure:       strings.EqualFold(getEnv("COOKIE_SECURE", "false"), "true"),
		StorageDriver:      getEnv("STORAGE_DRIVER", "local_encrypted"),
		StorageLocalDir:    getEnv("STORAGE_LOCAL_DIR", "./data/files"),
		StorageGCSBucket:   os.Getenv("STORAGE_GCS_BUCKET"),
		StorageGCSPrefix:   getEnv("STORAGE_GCS_PREFIX", "ca-compliance"),
		StorageGCSEndpoint: os.Getenv("STORAGE_GCS_ENDPOINT"),
		StorageEncKey:      encKey,
		WebDistDir:         getEnv("WEB_DIST_DIR", "/app/web"),
		LLMProvider:        llmProvider,
		LLMBaseURL:         getEnv("LLM_BASE_URL", "https://api.openai.com/v1"),
		LLMModel:           getEnv("LLM_MODEL", "gemma-4-31b-it"),
		LLMAPIKey:          os.Getenv("LLM_API_KEY"),
		TallyDefaultURL:    getEnv("TALLY_DEFAULT_URL", "http://127.0.0.1:9000"),
		JavaBin:            getEnv("JAVA_BIN", "java"),
		FVUJarPath:         os.Getenv("FVU_JAR_PATH"),
		SMTPHost:           os.Getenv("SMTP_HOST"),
		SMTPPort:           smtpPort,
		SMTPUser:           os.Getenv("SMTP_USER"),
		SMTPPass:           os.Getenv("SMTP_PASS"),
		SMTPFrom:           getEnv("SMTP_FROM", "alerts@ca-compliance.local"),
	}, nil
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func splitCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

package config

import (
	"errors"
	"fmt"
	"os"

	"github.com/joho/godotenv"
)

const defaultPort = "8080"

type Config struct {
	Port                       string
	FirebaseEnabled            bool
	FirebaseProjectID          string
	FirebaseCredentialsFile    string
	MongoEnabled               bool
	MongoURI                   string
	MongoDatabase              string
	JWTSecret                  string
	GoogleClientID             string
	BootstrapAdminEmails       string
	VaultEnabled               bool
	VaultAddr                  string
	VaultToken                 string
	VaultKVMount               string
	VaultKeysPathPrefix        string
	BesuEnabled                bool
	BesuWorkerEnabled          bool
	BesuRPCURL                 string
	BesuRPCURLs                string
	BesuChainID                string
	BesuContractAddress        string
	BesuFromAddress            string
	BesuPrivateKey             string
	BesuGasLimit               string
	BesuReceiptTimeoutSec      string
	BesuPendingIntervalSec     string
	FreshnessReviewIntervalSec string
	BesuVerifyIntervalSec      string
	BesuPendingBatchSize       string
	BesuVerifyBatchSize        string
	AlertWebhookURL            string
	AlertSlackWebhookURL       string
	AlertTelegramBotToken      string
	AlertTelegramChatID        string
	AlertSMTPHost              string
	AlertSMTPPort              string
	AlertSMTPUsername          string
	AlertSMTPPassword          string
	AlertSMTPFrom              string
	AlertSMTPTo                string
	AlertTimeoutSec            string
	IPFSEnabled                bool
	IPFSAPIURL                 string
	IPFSGatewayURL             string
	MediaMaxImageBytes         string
	MediaAllowedTypes          string
	MediaMaxClipBytes          string
	MediaAllowedClipTypes      string
	RateLimitBackend           string
	RateLimitCollection        string
	RateLimitMaxRequests       string
	RateLimitWindowSec         string
	AdminRateLimitMaxRequests  string
	AdminRateLimitWindowSec    string
	CacheBackend               string
	CachePrefix                string
	CacheTTLSeconds            string
	RedisAddr                  string
	RedisPassword              string
	RedisDB                    string
	AIProvider                 string
	OpenAIAPIKey               string
	OpenAIBaseURL              string
	OpenAIModel                string
	VisionPromptVersion        string
}

func Load() (Config, error) {
	loadDotEnvIfPresent()

	cfg := Config{
		Port:                    getEnvOrDefault("PORT", defaultPort),
		FirebaseEnabled:         os.Getenv("FIREBASE_ENABLED") == "true",
		FirebaseProjectID:       os.Getenv("FIREBASE_PROJECT_ID"),
		FirebaseCredentialsFile: os.Getenv("FIREBASE_CREDENTIALS_FILE"),
		MongoEnabled:            getEnvOrDefault("MONGODB_ENABLED", "true") == "true",
		MongoURI:                getEnvOrDefault("MONGODB_URI", "mongodb://127.0.0.1:27017"),
		MongoDatabase:           getEnvOrDefault("MONGODB_DATABASE", "vngrocery"),
		JWTSecret:               os.Getenv("JWT_SECRET"),
		GoogleClientID:          os.Getenv("GOOGLE_CLIENT_ID"),
		BootstrapAdminEmails:    os.Getenv("BOOTSTRAP_ADMIN_EMAILS"),
		VaultEnabled:            os.Getenv("VAULT_ENABLED") == "true",
		VaultAddr:               os.Getenv("VAULT_ADDR"),
		VaultToken:              os.Getenv("VAULT_TOKEN"),
		VaultKVMount:            getEnvOrDefault("VAULT_KV_MOUNT", "secret"),
		VaultKeysPathPrefix:     getEnvOrDefault("VAULT_KEYS_PATH_PREFIX", "account-keys"),
		BesuEnabled:             os.Getenv("BESU_ENABLED") == "true",
		BesuWorkerEnabled:       getEnvOrDefault("BESU_WORKER_ENABLED", "true") == "true",
		BesuRPCURL:              os.Getenv("BESU_RPC_URL"),
		BesuRPCURLs:             os.Getenv("BESU_RPC_URLS"),
		BesuChainID:             os.Getenv("BESU_CHAIN_ID"),
		BesuContractAddress:     os.Getenv("BESU_CONTRACT_ADDRESS"),
		BesuFromAddress:         os.Getenv("BESU_FROM_ADDRESS"),
		BesuPrivateKey:          os.Getenv("BESU_PRIVATE_KEY"),
		BesuGasLimit:            getEnvOrDefault("BESU_GAS_LIMIT", "250000"),
		BesuReceiptTimeoutSec:   getEnvOrDefault("BESU_RECEIPT_TIMEOUT_SEC", "30"),
		BesuPendingIntervalSec:  getEnvOrDefault("BESU_PENDING_INTERVAL_SEC", "3"),
		// How often the freshness review queue is drained. Batch size is not here
		// because an admin changes that at runtime through Settings.
		FreshnessReviewIntervalSec: getEnvOrDefault("FRESHNESS_REVIEW_INTERVAL_SEC", "15"),
		BesuVerifyIntervalSec:      getEnvOrDefault("BESU_VERIFY_INTERVAL_SEC", "8"),
		BesuPendingBatchSize:       getEnvOrDefault("BESU_PENDING_BATCH_SIZE", "25"),
		BesuVerifyBatchSize:        getEnvOrDefault("BESU_VERIFY_BATCH_SIZE", "50"),
		AlertWebhookURL:            os.Getenv("ALERT_WEBHOOK_URL"),
		AlertSlackWebhookURL:       os.Getenv("ALERT_SLACK_WEBHOOK_URL"),
		AlertTelegramBotToken:      os.Getenv("ALERT_TELEGRAM_BOT_TOKEN"),
		AlertTelegramChatID:        os.Getenv("ALERT_TELEGRAM_CHAT_ID"),
		AlertSMTPHost:              os.Getenv("ALERT_SMTP_HOST"),
		AlertSMTPPort:              getEnvOrDefault("ALERT_SMTP_PORT", "587"),
		AlertSMTPUsername:          os.Getenv("ALERT_SMTP_USERNAME"),
		AlertSMTPPassword:          os.Getenv("ALERT_SMTP_PASSWORD"),
		AlertSMTPFrom:              os.Getenv("ALERT_SMTP_FROM"),
		AlertSMTPTo:                os.Getenv("ALERT_SMTP_TO"),
		AlertTimeoutSec:            getEnvOrDefault("ALERT_TIMEOUT_SEC", "5"),
		IPFSEnabled:                os.Getenv("IPFS_ENABLED") == "true",
		IPFSAPIURL:                 os.Getenv("IPFS_API_URL"),
		IPFSGatewayURL:             getEnvOrDefault("IPFS_GATEWAY_URL", "http://127.0.0.1:8080"),
		MediaMaxImageBytes:         getEnvOrDefault("MEDIA_MAX_IMAGE_BYTES", "10485760"),
		MediaAllowedTypes:          getEnvOrDefault("MEDIA_ALLOWED_TYPES", "image/jpeg,image/png,image/webp"),
		MediaMaxClipBytes:          getEnvOrDefault("MEDIA_MAX_CLIP_BYTES", "52428800"),
		MediaAllowedClipTypes:      getEnvOrDefault("MEDIA_ALLOWED_CLIP_TYPES", "video/mp4,video/webm,video/quicktime,audio/mpeg,audio/mp4,audio/aac,audio/wav"),
		RateLimitBackend:           getEnvOrDefault("RATE_LIMIT_BACKEND", "memory"),
		RateLimitCollection:        getEnvOrDefault("RATE_LIMIT_COLLECTION", "rate_limits"),
		RateLimitMaxRequests:       getEnvOrDefault("RATE_LIMIT_MAX_REQUESTS", "120"),
		RateLimitWindowSec:         getEnvOrDefault("RATE_LIMIT_WINDOW_SEC", "60"),
		AdminRateLimitMaxRequests:  getEnvOrDefault("ADMIN_RATE_LIMIT_MAX_REQUESTS", "180"),
		AdminRateLimitWindowSec:    getEnvOrDefault("ADMIN_RATE_LIMIT_WINDOW_SEC", "60"),
		CacheBackend:               getEnvOrDefault("CACHE_BACKEND", "none"),
		CachePrefix:                getEnvOrDefault("CACHE_PREFIX", "vngrocery:cache:"),
		CacheTTLSeconds:            getEnvOrDefault("CACHE_TTL_SECONDS", "10"),
		RedisAddr:                  getEnvOrDefault("REDIS_ADDR", "127.0.0.1:6379"),
		RedisPassword:              os.Getenv("REDIS_PASSWORD"),
		RedisDB:                    getEnvOrDefault("REDIS_DB", "0"),
		AIProvider:                 getEnvOrDefault("AI_PROVIDER", "none"),
		OpenAIAPIKey:               os.Getenv("OPENAI_API_KEY"),
		OpenAIBaseURL:              getEnvOrDefault("OPENAI_BASE_URL", "https://api.openai.com/v1"),
		OpenAIModel:                getEnvOrDefault("OPENAI_MODEL", "gpt-4o-mini"),
		VisionPromptVersion:        getEnvOrDefault("VISION_PROMPT_VERSION", "v1"),
	}

	return cfg, cfg.Validate()
}

func loadDotEnvIfPresent() {
	_ = godotenv.Load()
}

func getEnvOrDefault(key, fallback string) string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}

	return value
}

func (c Config) Validate() error {
	if c.Port == "" {
		return fmt.Errorf("PORT must not be empty")
	}
	if c.JWTSecret == "" {
		return errors.New("JWT_SECRET is required")
	}
	if c.JWTSecret == "replace-with-a-long-random-secret" {
		return errors.New("JWT_SECRET must be changed from the default placeholder")
	}
	if c.UseMongo() {
		if c.MongoURI == "" {
			return errors.New("MONGODB_URI is required when MongoDB is enabled")
		}
		if c.MongoDatabase == "" {
			return errors.New("MONGODB_DATABASE is required when MongoDB is enabled")
		}
	} else if c.FirebaseCredentialsFile == "" {
		return errors.New("FIREBASE_CREDENTIALS_FILE is required when MongoDB is disabled")
	}
	if c.VaultEnabled {
		if c.VaultAddr == "" {
			return errors.New("VAULT_ADDR is required when VAULT_ENABLED=true")
		}
		if c.VaultToken == "" {
			return errors.New("VAULT_TOKEN is required when VAULT_ENABLED=true")
		}
		if c.VaultKVMount == "" {
			return errors.New("VAULT_KV_MOUNT is required when VAULT_ENABLED=true")
		}
		if c.VaultKeysPathPrefix == "" {
			return errors.New("VAULT_KEYS_PATH_PREFIX is required when VAULT_ENABLED=true")
		}
	}
	if c.BesuEnabled {
		if c.BesuRPCURL == "" && c.BesuRPCURLs == "" {
			return errors.New("BESU_RPC_URL or BESU_RPC_URLS is required when BESU_ENABLED=true")
		}
		if c.BesuContractAddress == "" {
			return errors.New("BESU_CONTRACT_ADDRESS is required when BESU_ENABLED=true")
		}
		if c.BesuPrivateKey == "" {
			return errors.New("BESU_PRIVATE_KEY is required when BESU_ENABLED=true (Besu requires eth_sendRawTransaction)")
		}
	}
	if c.IPFSEnabled && c.IPFSAPIURL == "" {
		return errors.New("IPFS_API_URL is required when IPFS_ENABLED=true")
	}
	if c.RateLimitBackend != "" && c.RateLimitBackend != "memory" && c.RateLimitBackend != "firestore" {
		return fmt.Errorf("unsupported RATE_LIMIT_BACKEND: %s", c.RateLimitBackend)
	}
	if c.CacheBackend != "" && c.CacheBackend != "none" && c.CacheBackend != "redis" {
		return fmt.Errorf("unsupported CACHE_BACKEND: %s", c.CacheBackend)
	}
	if c.CacheBackend == "redis" && c.RedisAddr == "" {
		return errors.New("REDIS_ADDR is required when CACHE_BACKEND=redis")
	}

	return nil
}

func (c Config) UseMongo() bool {
	return c.MongoEnabled
}

// VisionProviderHeuristic scores images with the offline colour estimator in
// pkg/vision instead of calling a model API.
//
// It exists because the freshness review queue needs a second opinion on every
// submitted score, and a deployment with no model key would otherwise have
// nothing to compare against. Named heuristic, not ai, everywhere it surfaces:
// it measures colour, it does not recognise produce.
const VisionProviderHeuristic = "heuristic"

const VisionProviderNone = "none"

func (c Config) HasVisionProvider() bool {
	if c.AIProvider == "" || c.AIProvider == VisionProviderNone {
		return false
	}
	return c.AIProvider == VisionProviderHeuristic || c.OpenAIAPIKey != ""
}

// UsesHeuristicVision reports whether scoring runs locally.
func (c Config) UsesHeuristicVision() bool {
	return c.AIProvider == VisionProviderHeuristic
}

func (c Config) ValidateVision() error {
	if !c.HasVisionProvider() {
		return nil
	}
	if c.AIProvider == "" {
		return errors.New("AI_PROVIDER must not be empty")
	}
	if c.AIProvider == VisionProviderHeuristic {
		// No key, base URL or model to check: the estimator runs in-process.
		return nil
	}
	if c.AIProvider != "openai" {
		return fmt.Errorf("unsupported AI_PROVIDER: %s", c.AIProvider)
	}
	if c.OpenAIBaseURL == "" {
		return errors.New("OPENAI_BASE_URL must not be empty")
	}
	if c.OpenAIModel == "" {
		return errors.New("OPENAI_MODEL must not be empty")
	}

	return nil
}

package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	Port                   string
	OpenRouterAPIKey       string
	GroqAPIKey             string
	OpenRouterBaseURL      string
	OpenRouterEmbeddingURL string
	GroqBaseURL            string
	CheapModelLimit        float64
	CheapEmbeddingLimit    float64
	PricePer1M             float64
	PriceEmbeddingPer1M    float64
	TopProviders           []string
	HTTPClientTimeout      int // dalam detik
	MaxFallbackModels      int
	TelegramBotToken       string
	TelegramChatID         string
	TelegramTopicID        int
}

func LoadConfig() *Config {
	if err := godotenv.Load(); err != nil {
		slog.Info("No .env file found, using system env or defaults")
	}

	// Membaca batas harga per 1 Juta Token (contoh: 0.5 Dolar). Default: 0.3 Dolar.
	pricePer1M, _ := strconv.ParseFloat(getEnv("MAX_PRICE_PER_1M", "0.3"), 64)

	// Konversi ke harga per 1 token yang digunakan oleh API OpenRouter
	cheapLimit := pricePer1M / 1000000.0

	// Membaca batas harga embedding
	priceEmbPer1M, _ := strconv.ParseFloat(getEnv("MAX_PRICE_EMBEDDING_PER_1M", "0.05"), 64)
	cheapEmbLimit := priceEmbPer1M / 1000000.0

	timeout, _ := strconv.Atoi(getEnv("HTTP_CLIENT_TIMEOUT", "10"))
	maxFallback, _ := strconv.Atoi(getEnv("MAX_FALLBACK_MODELS", "5"))
	topicID, _ := strconv.Atoi(getEnv("TELEGRAM_TOPIC_ID", "0"))

	topProvidersStr := getEnv("TOP_PROVIDERS", "google/,openai/,meta-llama/,deepseek/,anthropic/,mistralai/,nvidia/")
	topProviders := strings.Split(topProvidersStr, ",")

	return &Config{
		Port:                   getEnv("PORT", "8080"),
		OpenRouterAPIKey:       os.Getenv("OPENROUTER_API_KEY"),
		GroqAPIKey:             os.Getenv("GROQ_API_KEY"),
		OpenRouterBaseURL:      getEnv("OPENROUTER_BASE_URL", "https://openrouter.ai/api"),
		OpenRouterEmbeddingURL: getEnv("OPENROUTER_EMBEDDING_URL", "https://openrouter.ai/api/v1/embeddings/models"),
		GroqBaseURL:            getEnv("GROQ_BASE_URL", "https://api.groq.com/openai/v1"),
		CheapModelLimit:        cheapLimit,
		CheapEmbeddingLimit:    cheapEmbLimit,
		PricePer1M:             pricePer1M,
		PriceEmbeddingPer1M:    priceEmbPer1M,
		TopProviders:           topProviders,
		HTTPClientTimeout:      timeout,
		MaxFallbackModels:      maxFallback,
		TelegramBotToken:       os.Getenv("TELEGRAM_BOT_TOKEN"),
		TelegramChatID:         os.Getenv("TELEGRAM_CHAT_ID"),
		TelegramTopicID:        topicID,
	}
}

// SendTelegramWarning mengirimkan notifikasi ke grup Telegram
func (c *Config) SendTelegramWarning(message string) {
	if c.TelegramBotToken == "" || c.TelegramChatID == "" {
		return // Jangan kirim jika tidak ada token/chat ID
	}

	url := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", c.TelegramBotToken)

	payload := map[string]interface{}{
		"chat_id": c.TelegramChatID,
		"text":    message,
	}

	if c.TelegramTopicID > 0 {
		payload["message_thread_id"] = c.TelegramTopicID
	}

	jsonPayload, err := json.Marshal(payload)
	if err != nil {
		slog.Error("Failed to marshal telegram payload", "error", err)
		return
	}

	resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonPayload))
	if err != nil {
		slog.Error("Failed to send telegram warning", "error", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		slog.Info("Telegram warning sent successfully")
	} else {
		slog.Warn("Failed to send telegram warning", "status", resp.StatusCode)
	}
}

func getEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

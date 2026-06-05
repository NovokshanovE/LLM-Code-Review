package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	Addr               string
	MongoURI           string
	MongoDatabase      string
	ReviewsRoot        string
	RunnerImage        string
	RunnerNetwork      string
	RunnerCertsPath    string
	RunnerSSHPath      string
	RunnerUser         string
	RunnerGitSSLVerify bool
	WorkerConcurrency  int
	ModelsConfig       string
	Models             []Model
}

type Model struct {
	ProviderID string        `json:"providerId"`
	ModelID    string        `json:"modelId"`
	Label      string        `json:"label"`
	BaseURL    string        `json:"-"`
	APIKey     string        `json:"-"`
	Timeout    time.Duration `json:"-"`
}

func Load() (Config, error) {
	cfg := Config{
		Addr:               getenv("APP_ADDR", ":8080"),
		MongoURI:           getenv("MONGO_URI", "mongodb://localhost:27017"),
		MongoDatabase:      getenv("MONGO_DATABASE", "review_platform"),
		ReviewsRoot:        getenv("REVIEWS_ROOT", "./data/reviews"),
		RunnerImage:        getenv("RUNNER_IMAGE", "alpine/git:latest"),
		RunnerNetwork:      getenv("RUNNER_NETWORK", "bridge"),
		RunnerCertsPath:    getenv("RUNNER_CERTS_PATH", ""),
		RunnerSSHPath:      getenv("RUNNER_SSH_PATH", ""),
		RunnerUser:         getenv("RUNNER_USER", ""),
		RunnerGitSSLVerify: getenv("RUNNER_GIT_SSL_VERIFY", "true") != "false",
		WorkerConcurrency:  getenvInt("WORKER_CONCURRENCY", 1),
		ModelsConfig:       getenv("MODELS_CONFIG", "./config/models.json"),
	}

	models, err := loadModels(cfg.ModelsConfig)
	if err != nil {
		return Config{}, err
	}
	cfg.Models = models
	return cfg, nil
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func getenvInt(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 1 {
		return fallback
	}
	return parsed
}

type modelsConfig struct {
	Models []modelConfig `json:"models"`
}

type modelConfig struct {
	ProviderID string `json:"providerId"`
	ModelID    string `json:"modelId"`
	Label      string `json:"label"`
	BaseURL    string `json:"baseUrl"`
	APIKey     string `json:"apiKey"`
	TimeoutMs  int    `json:"timeoutMs"`
}

func loadModels(path string) ([]Model, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read models config: %w", err)
	}

	var parsed modelsConfig
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("parse models config: %w", err)
	}

	models := make([]Model, 0, len(parsed.Models))
	for _, item := range parsed.Models {
		if item.ProviderID == "" || item.ModelID == "" || item.BaseURL == "" {
			return nil, fmt.Errorf("models config item must contain providerId, modelId and baseUrl")
		}
		timeout := time.Duration(item.TimeoutMs) * time.Millisecond
		if timeout == 0 {
			timeout = 10 * time.Minute
		}
		label := item.Label
		if label == "" {
			label = item.ProviderID + " / " + item.ModelID
		}
		models = append(models, Model{
			ProviderID: item.ProviderID,
			ModelID:    item.ModelID,
			Label:      label,
			BaseURL:    item.BaseURL,
			APIKey:     item.APIKey,
			Timeout:    timeout,
		})
	}

	if len(models) == 0 {
		return nil, fmt.Errorf("models config has no models")
	}
	return models, nil
}

func (c Config) FindModel(providerID, modelID string) (Model, bool) {
	for _, model := range c.Models {
		if model.ProviderID == providerID && model.ModelID == modelID {
			return model, true
		}
	}
	return Model{}, false
}

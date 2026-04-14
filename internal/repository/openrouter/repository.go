package openrouter

import (
	"encoding/json"
	"fmt"
	"net/http"
	"oniroute/internal/config"
	"oniroute/internal/domain"
	"time"
)

type openRouterRepo struct {
	apiURL     string
	httpClient *http.Client
}

func NewRepository(cfg *config.Config) domain.ModelRepository {
	return &openRouterRepo{
		apiURL: cfg.OpenRouterBaseURL + "/v1/models",
		httpClient: &http.Client{
			Timeout: time.Duration(cfg.HTTPClientTimeout) * time.Second,
		},
	}
}

func (r *openRouterRepo) FetchAll() ([]domain.OpenRouterModel, error) {
	var apiResp struct {
		Data []domain.OpenRouterModel `json:"data"`
	}

	maxRetries := 3
	var err error
	var resp *http.Response

	for attempt := 1; attempt <= maxRetries; attempt++ {
		resp, err = r.httpClient.Get(r.apiURL)
		if err == nil && resp.StatusCode == http.StatusOK {
			defer resp.Body.Close()
			if decodeErr := json.NewDecoder(resp.Body).Decode(&apiResp); decodeErr != nil {
				return nil, decodeErr
			}
			return apiResp.Data, nil
		}

		if resp != nil {
			resp.Body.Close()
		}

		if attempt < maxRetries {
			// Exponential backoff retry (2s, 4s...)
			time.Sleep(time.Duration(attempt*2) * time.Second)
		}
	}

	if err != nil {
		return nil, fmt.Errorf("failed to fetch models after %d attempts: %w", maxRetries, err)
	}
	return nil, fmt.Errorf("failed to fetch models after %d attempts, last status: %d", maxRetries, resp.StatusCode)
}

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
	apiURL       string
	embeddingURL string
	httpClient   *http.Client
}

func NewRepository(cfg *config.Config) domain.ModelRepository {
	return &openRouterRepo{
		apiURL:       cfg.OpenRouterBaseURL + "/v1/models",
		embeddingURL: cfg.OpenRouterEmbeddingURL,
		httpClient: &http.Client{
			Timeout: time.Duration(cfg.HTTPClientTimeout) * time.Second,
		},
	}
}

func (r *openRouterRepo) FetchAll() ([]domain.OpenRouterModel, error) {
	// 1. Fetch from Chat models
	chatModels, err := r.doFetch(r.apiURL)
	if err != nil {
		return nil, err
	}

	// 2. Fetch from Embedding models
	embedModels, err := r.doFetch(r.embeddingURL)
	if err != nil {
		// Jika embedding URL gagal, kita lanjut saja dengan chat models
		// agar tidak mematikan fitur completion jika hanya list embedding yang bermasalah.
		return chatModels, nil
	}

	// 3. Merge & De-duplicate
	modelMap := make(map[string]domain.OpenRouterModel)
	for _, m := range chatModels {
		modelMap[m.ID] = m
	}
	for _, m := range embedModels {
		modelMap[m.ID] = m
	}

	final := make([]domain.OpenRouterModel, 0, len(modelMap))
	for _, m := range modelMap {
		final = append(final, m)
	}

	return final, nil
}

func (r *openRouterRepo) doFetch(url string) ([]domain.OpenRouterModel, error) {
	var apiResp struct {
		Data []domain.OpenRouterModel `json:"data"`
	}

	maxRetries := 3
	var err error
	var resp *http.Response

	for attempt := 1; attempt <= maxRetries; attempt++ {
		resp, err = r.httpClient.Get(url)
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
			time.Sleep(time.Duration(attempt*2) * time.Second)
		}
	}

	if err != nil {
		return nil, fmt.Errorf("failed to fetch from %s: %w", url, err)
	}
	return nil, fmt.Errorf("failed to fetch from %s, status: %d", url, resp.StatusCode)
}

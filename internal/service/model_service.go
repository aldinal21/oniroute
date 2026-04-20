package service

import (
	"log/slog"
	"oniroute/internal/config"
	"oniroute/internal/domain"
	"sort"
	"strconv"
	"sync"
	"time"
)

type modelService struct {
	repo      domain.ModelRepository
	cfg       *config.Config
	cache     []domain.OpenRouterModel
	lastFetch time.Time
	mu        sync.RWMutex
}

func NewModelService(repo domain.ModelRepository, cfg *config.Config) domain.ModelService {
	return &modelService{
		repo: repo,
		cfg:  cfg,
	}
}

// fetchAndFilter menarik data dari OpenRouter secara real-time dan memfilternya
func (s *modelService) fetchAndFilter() ([]domain.OpenRouterModel, []domain.OpenRouterModel, error) {
	all, err := s.getModelsCached()
	if err != nil {
		return nil, nil, err
	}

	var free []domain.OpenRouterModel
	var cheap []domain.OpenRouterModel

	for _, m := range all {
		if !m.IsTextModel() {
			continue
		}
		p, _ := strconv.ParseFloat(m.Pricing.Prompt, 64)
		c, _ := strconv.ParseFloat(m.Pricing.Completion, 64)

		if p == 0 && c == 0 {
			free = append(free, m)
		} else if p <= s.cfg.CheapModelLimit && c <= s.cfg.CheapModelLimit {
			cheap = append(cheap, m)
		}
	}

	// Smart Sorting
	s.sortBest(free)
	s.sortBest(cheap)

	cacheSize := s.cfg.MaxFallbackModels * 2
	if cacheSize < 10 {
		cacheSize = 10
	}

	freeModels := limitList(free, cacheSize)
	cheapModels := limitList(cheap, cacheSize)

	slog.Info("Models fetched real-time", "free", len(freeModels), "cheap", len(cheapModels))
	return freeModels, cheapModels, nil
}

func (s *modelService) GetEmbeddingFallbacks(category string) (*domain.FallbackPlan, error) {
	all, err := s.getModelsCached()
	if err != nil {
		return nil, err
	}

	var freeModels []domain.OpenRouterModel
	var cheapModels []domain.OpenRouterModel

	for _, m := range all {
		if !m.IsEmbeddingModel() {
			continue
		}
		p, _ := strconv.ParseFloat(m.Pricing.Prompt, 64)
		// Gunakan CheapEmbeddingLimit khusus untuk embedding
		if p == 0 {
			freeModels = append(freeModels, m)
		} else if p <= s.cfg.CheapEmbeddingLimit {
			cheapModels = append(cheapModels, m)
		}
	}

	// Sort both lists by score
	s.sortBest(freeModels)
	s.sortBest(cheapModels)

	max := s.cfg.MaxFallbackModels
	plan := &domain.FallbackPlan{
		Free:  []string{},
		Cheap: []string{},
	}

	switch category {
	case "free":
		for _, m := range freeModels {
			if len(plan.Free) < max {
				plan.Free = append(plan.Free, m.ID)
			}
		}
	case "cheap":
		for _, m := range cheapModels {
			if len(plan.Cheap) < max {
				plan.Cheap = append(plan.Cheap, m.ID)
			}
		}
	case "auto":
		// Greedy Filling untuk Embedding (isi semaksimal mungkin)
		for _, m := range freeModels {
			if len(plan.Free) < max {
				plan.Free = append(plan.Free, m.ID)
			}
		}
		// Selalu siapkan N cheap model sebagai cadangan strategis
		for _, m := range cheapModels {
			if len(plan.Cheap) < max {
				plan.Cheap = append(plan.Cheap, m.ID)
			}
		}
	}

	return plan, nil
}

func (s *modelService) GetFilteredModels() ([]domain.OpenRouterModel, []domain.OpenRouterModel, error) {
	return s.fetchAndFilter()
}

func (s *modelService) GetAutoFallbacks(minContextLength int) (*domain.FallbackPlan, error) {
	freeModels, cheapModels, err := s.fetchAndFilter()
	if err != nil {
		return nil, err
	}

	max := s.cfg.MaxFallbackModels
	freeLimit := max / 2
	plan := &domain.FallbackPlan{
		Free:  []string{},
		Cheap: []string{},
	}

	// Balanced Strategy untuk Chat
	// 1. Ambil model gratis (sampai N/2 limit)
	for _, m := range freeModels {
		if m.ContextLength >= minContextLength && len(plan.Free) < freeLimit {
			plan.Free = append(plan.Free, m.ID)
		}
	}

	// 2. Ambil model murah (sampai N limit penuh) - untuk antisipasi quota free abis
	for _, m := range cheapModels {
		if m.ContextLength >= minContextLength && len(plan.Cheap) < max {
			plan.Cheap = append(plan.Cheap, m.ID)
		}
	}

	// PENYELAMAT: Pastikan ada minimal satu model dengan context sangat besar di akhir (jika belum ada)
	// Kita cari model termurah yang punya context >= 128k
	if len(plan.Cheap) > 0 {
		hasLargeContext := false
		for _, id := range plan.Cheap {
			for _, m := range cheapModels {
				if m.ID == id && m.ContextLength >= 128000 {
					hasLargeContext = true
					break
				}
			}
		}
		if !hasLargeContext {
			for _, m := range cheapModels {
				if m.ContextLength >= 128000 {
					plan.Cheap = append(plan.Cheap, m.ID)
					break // Ambil satu saja sebagai penyelamat terakhir
				}
			}
		}
	}

	return plan, nil
}

func (s *modelService) GetFreeFallbacks(minContextLength int) ([]string, error) {
	freeModels, _, err := s.fetchAndFilter()
	if err != nil {
		return nil, err
	}

	var ids []string
	max := s.cfg.MaxFallbackModels

	for _, m := range freeModels {
		if m.ContextLength >= minContextLength && len(ids) < max {
			ids = append(ids, m.ID)
		}
	}
	return ids, nil
}

func (s *modelService) GetCheapFallbacks(minContextLength int) ([]string, error) {
	_, cheapModels, err := s.fetchAndFilter()
	if err != nil {
		return nil, err
	}

	var ids []string
	max := s.cfg.MaxFallbackModels

	for _, m := range cheapModels {
		if m.ContextLength >= minContextLength && len(ids) < max {
			ids = append(ids, m.ID)
		}
	}
	return ids, nil
}

func (s *modelService) sortBest(list []domain.OpenRouterModel) {
	sort.Slice(list, func(i, j int) bool {
		return s.calculateScore(list[i]) > s.calculateScore(list[j])
	})
}

func (s *modelService) calculateScore(m domain.OpenRouterModel) int64 {
	var score int64
	// 1. Brand Bonus (Dijinakkan dari 1M menjadi 20k)
	// Memberikan keunggulan untuk provider terpercaya, tapi tidak absolut.
	for _, p := range s.cfg.TopProviders {
		if len(m.ID) >= len(p) && m.ID[:len(p)] == p {
			score += 20000
			break
		}
	}
	// 2. Context Length (1 point per token)
	score += int64(m.ContextLength)

	// 3. Price Penalty (Semakin mahal, skor semakin berkurang)
	// p adalah harga per token. $1 per 1M token = 0.000001.
	// Kita kalikan 100 juta agar nilainya signifikan (100k points per $1/1M tokens).
	p, _ := strconv.ParseFloat(m.Pricing.Prompt, 64)
	pricePenalty := int64(p * 100000000.0)
	score -= pricePenalty

	// 4. Age Bonus (Model baru lebih segar)
	// Kita perkecil pembaginya agar lebih sensitif terhadap kebaruan.
	score += (m.Created / 1000)

	return score
}

// getModelsCached Fetch models from repo with a 30-second TTL cache to prevent overloading providers
func (s *modelService) getModelsCached() ([]domain.OpenRouterModel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// 1. Check Cache (TTL 30 detik)
	if !s.lastFetch.IsZero() && time.Since(s.lastFetch) < 30*time.Second {
		return s.cache, nil
	}

	// 2. Fetch Fresh
	all, err := s.repo.FetchAll()
	if err != nil {
		return nil, err
	}

	// 3. DISCOVERY SEED (Self-Healing Logic)
	// Jika model-model kritikal di bawah ini tidak ada di list (karena di-hide OpenRouter),
	// kita sisipkan secara manual agar radar scoring kita tetap bisa melihat mereka.
	seeds := []domain.OpenRouterModel{
		{ID: "qwen/qwen3-embedding-8b", ContextLength: 32768},
		{ID: "openai/text-embedding-3-small", ContextLength: 8192},
		{ID: "openai/text-embedding-3-large", ContextLength: 8192},
		{ID: "google/text-embedding-004", ContextLength: 3000},
		{ID: "nvidia/llama-nemotron-embed-vl-1b-v2:free", ContextLength: 16384},
		{ID: "nomic/nomic-embed-text-v1.5:free", ContextLength: 8192},
	}
	// Tambahkan pricing secara terpisah karena anonymous struct
	seeds[0].Pricing.Prompt = "0.00000001"
	seeds[1].Pricing.Prompt = "0.00000002"
	seeds[2].Pricing.Prompt = "0.00000013"
	seeds[3].Pricing.Prompt = "0.00000001"
	seeds[4].Pricing.Prompt = "0"
	seeds[5].Pricing.Prompt = "0"

	for _, seed := range seeds {
		exists := false
		for _, m := range all {
			if m.ID == seed.ID {
				exists = true
				break
			}
		}
		if !exists {
			// Sisipkan dengan data minimal
			seed.Created = time.Now().Unix()
			all = append(all, seed)
		}
	}

	s.cache = all
	s.lastFetch = time.Now()

	slog.Debug("Model cache updated", "total", len(all))
	return all, nil
}

func limitList(list []domain.OpenRouterModel, n int) []domain.OpenRouterModel {
	if len(list) > n {
		return list[:n]
	}
	return list
}

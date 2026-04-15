package service

import (
	"log/slog"
	"oniroute/internal/config"
	"oniroute/internal/domain"
	"sort"
	"strconv"
)

type modelService struct {
	repo domain.ModelRepository
	cfg  *config.Config
}

func NewModelService(repo domain.ModelRepository, cfg *config.Config) domain.ModelService {
	return &modelService{repo: repo, cfg: cfg}
}

// fetchAndFilter menarik data dari OpenRouter secara real-time dan memfilternya
func (s *modelService) fetchAndFilter() ([]domain.OpenRouterModel, []domain.OpenRouterModel, error) {
	all, err := s.repo.FetchAll()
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

func (s *modelService) GetEmbeddingFallbacks(category string) ([]string, error) {
	all, err := s.repo.FetchAll()
	if err != nil {
		return nil, err
	}

	var ids []string
	for _, m := range all {
		if !m.IsEmbeddingModel() {
			continue
		}

		p, _ := strconv.ParseFloat(m.Pricing.Prompt, 64)
		if category == "free" && p == 0 {
			ids = append(ids, m.ID)
		} else if category == "cheap" && p <= s.cfg.CheapModelLimit {
			ids = append(ids, m.ID)
		} else if category == "auto" {
			// Auto: Masukkan semua yang gratis atau murah ke dalam satu list
			// (Kita prioritaskan yang gratis nanti di handler)
			if p <= s.cfg.CheapModelLimit {
				ids = append(ids, m.ID)
			}
		}
	}
	
	// Sort by popularity/score (kita gunakan logika skor yang sudah ada)
	sort.Slice(ids, func(i, j int) bool {
		// Cari model asli untuk scoring
		var mi, mj domain.OpenRouterModel
		for _, m := range all {
			if m.ID == ids[i] { mi = m }
			if m.ID == ids[j] { mj = m }
		}
		return s.calculateScore(mi) > s.calculateScore(mj)
	})

	return ids, nil
}

func (s *modelService) GetFilteredModels() ([]domain.OpenRouterModel, []domain.OpenRouterModel, error) {
	return s.fetchAndFilter()
}

func (s *modelService) GetAutoFallbacks(minContextLength int) ([]string, error) {
	freeModels, cheapModels, err := s.fetchAndFilter()
	if err != nil {
		return nil, err
	}

	var ids []string
	max := s.cfg.MaxFallbackModels
	freeLimit := max / 2

	// Prioritas: Cari model gratis dengan context yang cukup
	for _, m := range freeModels {
		if m.ContextLength >= minContextLength && len(ids) < freeLimit {
			ids = append(ids, m.ID)
		}
	}
	// Tambahkan model murah sebagai backup
	for _, m := range cheapModels {
		if m.ContextLength >= minContextLength && len(ids) < max {
			ids = append(ids, m.ID)
		}
	}

	// PENYELAMAT: Pastikan ada minimal satu model dengan context sangat besar di akhir (jika belum ada)
	// Kita cari model termurah yang punya context >= 128k
	if len(ids) > 0 {
		hasLargeContext := false
		for _, id := range ids {
			for _, m := range append(freeModels, cheapModels...) {
				if m.ID == id && m.ContextLength >= 128000 {
					hasLargeContext = true; break
				}
			}
		}
		if !hasLargeContext {
			for _, m := range append(freeModels, cheapModels...) {
				if m.ContextLength >= 128000 {
					ids = append(ids, m.ID)
					break // Ambil satu saja sebagai penyelamat terakhir
				}
			}
		}
	}

	return ids, nil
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
	for _, p := range s.cfg.TopProviders {
		if len(m.ID) >= len(p) && m.ID[:len(p)] == p {
			score += 1000000000
			break
		}
	}
	score += int64(m.ContextLength)
	score += (m.Created / 100)
	return score
}

func limitList(list []domain.OpenRouterModel, n int) []domain.OpenRouterModel {
	if len(list) > n {
		return list[:n]
	}
	return list
}
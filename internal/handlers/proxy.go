package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"oniroute/internal/config"
	"oniroute/internal/domain"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"
)

// SwaggerFallbackResponse is an alias for the domain struct to help documentation generation
type SwaggerFallbackResponse = domain.SwaggerFallbackResponse

// SendOpenAIError mengirimkan response HTTP error dengan format JSON standar OpenAI
func SendOpenAIError(c echo.Context, status int, message string, errType string) error {
	var openAIError domain.OpenAIErrorFormat
	openAIError.Error.Message = message
	openAIError.Error.Type = errType
	return c.JSON(status, openAIError)
}

type ProxyHandler struct {
	Config       *config.Config
	ModelService domain.ModelService
}

func NewProxyHandler(cfg *config.Config, svc domain.ModelService) *ProxyHandler {
	return &ProxyHandler{Config: cfg, ModelService: svc}
}

// OniProxyHandler handles chat completions with smart fallbacks
// @Summary OpenAI Chat Completions Proxy
// @Description Proxy chat requests to various AI providers with model aliasing (auto, free, cheap)
// @Tags completions
// @Accept json
// @Produce json
// @Param X-Provider header string false "Provider name (openrouter, groq)"
// @Param body body domain.SwaggerChatRequest true "OpenAI Chat Request Body"
// @Success 200 {object} domain.ChatCompletionResponse
// @Router /v1/chat/completions [post]
func (h *ProxyHandler) OniProxyHandler(c echo.Context) error {
	r := c.Request()
	w := c.Response().Writer

	providerName := r.Header.Get("X-Provider")
	if providerName == "" {
		providerName = "openrouter"
	}

	providers := map[string]struct {
		BaseURL string
		APIKey  string
	}{
		"openrouter": {BaseURL: h.Config.OpenRouterBaseURL, APIKey: h.Config.OpenRouterAPIKey},
		"groq":       {BaseURL: h.Config.GroqBaseURL, APIKey: h.Config.GroqAPIKey},
	}

	selected, exists := providers[providerName]
	if !exists {
		slog.Warn("Unsupported provider requested", "provider", providerName)
		return SendOpenAIError(c, http.StatusBadRequest, "Provider not supported", "invalid_request_error")
	}

	// Groq dan lainnya (Non-OpenRouter) gunakan Reverse Proxy standar
	if providerName != "openrouter" {
		h.serveReverseProxy(w, r, selected.BaseURL, selected.APIKey, providerName)
		return nil
	}

	// KHUSUS OPENROUTER: Gunakan Custom Fallback Loop
	return h.handleOpenRouterFallbackLoop(c, r, selected.BaseURL, selected.APIKey)
}

func (h *ProxyHandler) handleOpenRouterFallbackLoop(c echo.Context, r *http.Request, baseURL, apiKey string) error {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return SendOpenAIError(c, http.StatusBadRequest, "Failed to read request body", "invalid_request_error")
	}
	r.Body = io.NopCloser(bytes.NewBuffer(body)) // restore

	var req domain.ChatCompletionRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return SendOpenAIError(c, http.StatusBadRequest, "Invalid JSON payload", "invalid_request_error")
	}

	// Tebakan token context
	estimatedTokens := int(float64(len(body)/4) * 1.2)
	if estimatedTokens < 4000 {
		estimatedTokens = 4000
	}

	var plan *domain.FallbackPlan
	var errFetch error

	switch req.Model {
	case "auto":
		plan, errFetch = h.ModelService.GetAutoFallbacks(estimatedTokens)
	case "free":
		var ids []string
		ids, errFetch = h.ModelService.GetFreeFallbacks(estimatedTokens)
		plan = &domain.FallbackPlan{Free: ids}
	case "cheap":
		var ids []string
		ids, errFetch = h.ModelService.GetCheapFallbacks(estimatedTokens)
		plan = &domain.FallbackPlan{Cheap: ids}
	default:
		// Jika model custom, coba 1 kali saja
		plan = &domain.FallbackPlan{Cheap: []string{req.Model}}
	}

	if errFetch != nil {
		slog.Error("Failed to fetch models", "error", errFetch)
		return SendOpenAIError(c, http.StatusInternalServerError, "Failed to fetch model list from provider", "api_error")
	}

	// Flatten models for logging only
	slog.Info("Starting fallback plan", "free", len(plan.Free), "cheap", len(plan.Cheap))

	targetURL := baseURL + "/v1/chat/completions"
	client := &http.Client{Timeout: 60 * time.Second}

	// 1. Coba daftar FREE
	for i, modelID := range plan.Free {
		errStr, success := h.tryModel(c, &req, modelID, targetURL, apiKey, client, i+1, len(plan.Free))
		if success {
			return nil
		}

		// STRATEGIC SKIP: Jika kena Quota Exceeded di model FREE, langsung loncat ke daftar CHEAP
		if isQuotaError(errStr) {
			slog.Warn("Free quota detected, skipping directly to cheap models...", "reason", errStr)
			break
		}

		if containsContextError(errStr) {
			slog.Info("Context length exceeded for free model, trying next...", "model", modelID)
			continue
		}
	}

	// 2. Coba daftar CHEAP
	for i, modelID := range plan.Cheap {
		errStr, success := h.tryModel(c, &req, modelID, targetURL, apiKey, client, i+1, len(plan.Cheap))
		if success {
			return nil
		}

		if containsContextError(errStr) {
			slog.Info("Context length exceeded for cheap model, trying next...", "model", modelID)
			continue
		}
	}

	return SendOpenAIError(c, http.StatusBadGateway, "All fallback models failed or prompt too long for all candidates", "api_error")
}

// tryModel mengeksekusi request ke provider dan menangani hasilnya.
// Mengembalikan error body (jika gagal) dan status success (boolean).
func (h *ProxyHandler) tryModel(c echo.Context, req *domain.ChatCompletionRequest, modelID, targetURL, apiKey string, client *http.Client, index, total int) (string, bool) {
	req.Model = modelID
	newBody, _ := json.Marshal(req)

	proxyReq, _ := http.NewRequest(http.MethodPost, targetURL, bytes.NewBuffer(newBody))
	proxyReq.Header.Set("Content-Type", "application/json")
	proxyReq.Header.Set("Authorization", "Bearer "+apiKey)
	proxyReq.Header.Set("HTTP-Referer", "https://onimono.com")
	proxyReq.Header.Set("X-Title", "OniRoute Gateway")

	slog.Info(fmt.Sprintf("Trying model [%d/%d]: %s", index, total, modelID))
	resp, err := client.Do(proxyReq)
	if err != nil {
		slog.Warn("Request failed (network)", "model", modelID, "error", err)
		return err.Error(), false
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		// Salin header ke client
		for k, vv := range resp.Header {
			for _, v := range vv {
				c.Response().Header().Add(k, v)
			}
		}
		c.Response().WriteHeader(http.StatusOK)
		_, err = io.Copy(c.Response().Writer, resp.Body)
		if err == nil {
			slog.Info("Request success", "model", modelID)
			return "", true
		}
		return err.Error(), false
	}

	errBody, _ := io.ReadAll(resp.Body)
	errStr := string(errBody)
	slog.Warn("Request rejected by upstream", "model", modelID, "status", resp.StatusCode, "response", errStr)
	return errStr, false
}

// containsContextError mengecek apakah pesan error mengandung indikasi context length exceeded
func containsContextError(errBody string) bool {
	lowerErr := bytes.ToLower([]byte(errBody))
	keywords := [][]byte{
		[]byte("context_length"),
		[]byte("context length"),
		[]byte("too long"),
		[]byte("maximum context"),
		[]byte("token limit"),
	}
	for _, kw := range keywords {
		if bytes.Contains(lowerErr, kw) {
			return true
		}
	}
	return false
}

func isQuotaError(errBody string) bool {
	lowerErr := bytes.ToLower([]byte(errBody))
	keywords := [][]byte{
		[]byte("quota exceeded"),
		[]byte("insufficient credits"),
		[]byte("credit limit"),
		[]byte("insufficient balance"),
	}
	for _, kw := range keywords {
		if bytes.Contains(lowerErr, kw) {
			return true
		}
	}
	return false
}

// modifyPayload dihapus karena sudah di-inline ke handleOpenRouterFallbackLoop

func (h *ProxyHandler) serveReverseProxy(w http.ResponseWriter, r *http.Request, baseURL, apiKey, providerName string) {
	target, _ := url.Parse(baseURL)
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Header.Del("Authorization")
			if apiKey != "" {
				pr.Out.Header.Set("Authorization", "Bearer "+apiKey)
			}
			if providerName == "openrouter" {
				pr.Out.Header.Set("HTTP-Referer", "https://onimono.com")
				pr.Out.Header.Set("X-Title", "OniRoute Gateway")
			}
		},
	}

	proxy.ServeHTTP(w, r)
}

// OniEmbeddingsHandler handles embeddings requests by bypassing to the selected provider
// @Summary OpenAI Embeddings Proxy
// @Description Proxy embeddings requests to various AI providers with auto-selection (auto, free, cheap)
// @Tags embeddings
// @Accept json
// @Produce json
// @Param X-Provider header string false "Provider name (openrouter, groq)"
// @Param body body domain.SwaggerEmbeddingsRequest true "Embeddings Request Body"
// @Success 200 {object} domain.EmbeddingResponse
// @Router /v1/embeddings [post]
func (h *ProxyHandler) OniEmbeddingsHandler(c echo.Context) error {
	r := c.Request()

	providerName := r.Header.Get("X-Provider")
	if providerName == "" {
		providerName = "openrouter"
	}

	providers := map[string]struct {
		BaseURL string
		APIKey  string
	}{
		"openrouter": {BaseURL: h.Config.OpenRouterBaseURL, APIKey: h.Config.OpenRouterAPIKey},
		"groq":       {BaseURL: h.Config.GroqBaseURL, APIKey: h.Config.GroqAPIKey},
	}

	selected, exists := providers[providerName]
	if !exists {
		return SendOpenAIError(c, http.StatusBadRequest, "Provider not supported", "invalid_request_error")
	}

	// Baca Body
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return SendOpenAIError(c, http.StatusBadRequest, "Failed to read request body", "invalid_request_error")
	}

	var req domain.EmbeddingsRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return SendOpenAIError(c, http.StatusBadRequest, "Invalid JSON payload", "invalid_request_error")
	}

	// VALIDASI: Dimensions sekarang WAJIB (Required)
	if req.Dimensions <= 0 {
		return SendOpenAIError(c, http.StatusBadRequest, "Missing or invalid 'dimensions' parameter. This field is required by OniRoute.", "invalid_request_error")
	}
	if req.Dimensions > 4096 {
		return SendOpenAIError(c, http.StatusBadRequest, "Parameter 'dimensions' is too large (max 4096).", "invalid_request_error")
	}
	targetDim := req.Dimensions

	var plan *domain.FallbackPlan

	// Map aliases
	modelAliases := map[string]string{
		"oni-embedding-cheap": "cheap",
		"oni-embedding-free":  "free",
	}

	requestedModel := req.Model
	if alias, exists := modelAliases[requestedModel]; exists {
		requestedModel = alias
	}

	if requestedModel == "auto" || requestedModel == "free" || requestedModel == "cheap" {
		plan, _ = h.ModelService.GetEmbeddingFallbacks(requestedModel)
	} else {
		plan = &domain.FallbackPlan{Cheap: []string{requestedModel}}
	}

	if plan == nil || (len(plan.Free) == 0 && len(plan.Cheap) == 0) {
		plan, _ = h.ModelService.GetEmbeddingFallbacks("auto")
	}

	// Batasi jumlah fallback sesuai .env (MAX_FALLBACK_MODELS)
	if len(plan.Free) > h.Config.MaxFallbackModels {
		plan.Free = plan.Free[:h.Config.MaxFallbackModels]
	}
	if len(plan.Cheap) > h.Config.MaxFallbackModels {
		plan.Cheap = plan.Cheap[:h.Config.MaxFallbackModels]
	}

	slog.Info("Starting embedding fallback plan", "free", len(plan.Free), "cheap", len(plan.Cheap), "requested_dim", targetDim)

	client := &http.Client{Timeout: 30 * time.Second}
	targetURL := selected.BaseURL + "/v1/embeddings"
	mismatchCount := 0

	// Gabungkan list untuk loop embedding (Embedding pakai sequential trial saja, tapi sadar Quota)
	// Kita prioritaskan Free lalu Cheap
	allToTry := append(plan.Free, plan.Cheap...)

	for i, modelID := range allToTry {
		req.Model = modelID
		req.Dimensions = targetDim // Kirim ke provider (beberapa model support ini)

		newBody, _ := json.Marshal(req)
		proxyReq, _ := http.NewRequest(http.MethodPost, targetURL, bytes.NewBuffer(newBody))
		proxyReq.Header.Set("Content-Type", "application/json")
		proxyReq.Header.Set("Authorization", "Bearer "+selected.APIKey)

		slog.Info(fmt.Sprintf("Trying embedding model [%d/%d]: %s", i+1, len(allToTry), modelID))
		resp, err := client.Do(proxyReq)
		if err != nil {
			slog.Warn("Embedding request failed (network)", "model", modelID, "error", err)
			continue
		}

		errBody, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			errStr := string(errBody)
			slog.Warn("Upstream embedding error", "model", modelID, "status", resp.StatusCode, "body", errStr)

			// STRATEGIC SKIP (Khusus Embedding juga kalau mau agresif)
			if isQuotaError(errStr) && i < len(plan.Free) {
				slog.Warn("Free embedding quota detected, jumping to cheap models...")
				// Lompati sisa model Free
				i = len(plan.Free) - 1
				continue
			}
			continue
		}

		// Decode untuk QC & Truncation (dari errBody yang sudah dibaca)
		var embResp domain.EmbeddingResponse
		if err := json.Unmarshal(errBody, &embResp); err != nil {
			continue
		}

		// --- QUALITY CONTROL (QC) ---
		if len(embResp.Data) == 0 || len(embResp.Data[0].Embedding) == 0 {
			slog.Warn("QC Failed: Empty embedding data", "model", modelID)
			continue
		}

		// --- DYNAMIC DIMENSIONS (QC & Truncation) ---
		isDimMismatch := false
		for j := range embResp.Data {
			currentDim := len(embResp.Data[j].Embedding)
			if currentDim < targetDim {
				slog.Warn("QC Failed: Model dimension too small", "model", modelID, "got", currentDim, "required", targetDim)
				isDimMismatch = true
				break
			}
			if currentDim > targetDim {
				embResp.Data[j].Embedding = embResp.Data[j].Embedding[:targetDim]
			}
		}

		if isDimMismatch {
			mismatchCount++
			continue
		}

		// Berhasil!
		slog.Info("Embedding success", "model", modelID, "dim", len(embResp.Data[0].Embedding))
		return c.JSON(http.StatusOK, embResp)
	}

	// Jika sampai sini berarti semua model gagal
	if mismatchCount > 0 && mismatchCount == len(allToTry) {
		return SendOpenAIError(c, http.StatusBadRequest,
			fmt.Sprintf("Requested dimensions (%d) exceed the native capacity of all available models in the fallback pool. Tip: Try 1024 or 1536 for better compatibility.", targetDim),
			"invalid_request_error")
	}

	return SendOpenAIError(c, http.StatusBadGateway, "All embedding fallback models failed or returned invalid data", "api_error")
}

// OpenAIModels returns models in standard OpenAI format
// @Summary OpenAI Compatible Models List
// @Description List of models for OpenAI clients with pricing info
// @Tags models
// @Produce json
// @Success 200 {object} domain.ModelListResponse
// @Router /v1/models [get]
func (h *ProxyHandler) OpenAIModels(c echo.Context) error {
	free, cheap, err := h.ModelService.GetFilteredModels()
	if err != nil {
		slog.Error("Failed to fetch models", "error", err)
		return SendOpenAIError(c, http.StatusInternalServerError, "Failed to fetch models from OpenRouter", "api_error")
	}

	var data []domain.ModelItem

	// Virtual 'auto' model for standard clients
	data = append(data, domain.ModelItem{
		ID:      "auto",
		Name:    "OniRoute Auto (Best Free + Cheap Backup)",
		Object:  "model",
		Created: time.Now().Unix(),
		OwnedBy: "oniroute",
	})

	// Virtual Embedding models
	data = append(data, domain.ModelItem{
		ID:      "oni-embedding-cheap",
		Name:    "OniRoute Embedding Cheap (OpenAI 3-Small)",
		Object:  "model",
		Created: time.Now().Unix(),
		OwnedBy: "oniroute",
	})
	data = append(data, domain.ModelItem{
		ID:      "oni-embedding-free",
		Name:    "OniRoute Embedding Free (Nomic 1.5)",
		Object:  "model",
		Created: time.Now().Unix(),
		OwnedBy: "oniroute",
	})

	for _, m := range append(free, cheap...) {
		// Calculate pricing for the name label
		p, _ := strconv.ParseFloat(m.Pricing.Prompt, 64)
		promptPerM := p * 1000000

		pricingInfo := fmt.Sprintf("($%.2f/1M)", promptPerM)
		if promptPerM == 0 {
			pricingInfo = "(FREE)"
		}

		data = append(data, domain.ModelItem{
			ID:      m.ID,
			Object:  "model",
			Created: m.Created,
			OwnedBy: "oniroute",
			Name:    fmt.Sprintf("%s %s", m.ID, pricingInfo),
		})
	}

	return c.JSON(http.StatusOK, domain.ModelListResponse{
		Object: "list",
		Data:   data,
	})
}

// GetModels returns the list of filtered models
// @Summary List Filtered Models (Oni Format)
// @Description Get newest free and cheap models from OpenRouter
// @Tags models
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /v1/models/oni [get]
func (h *ProxyHandler) GetModels(c echo.Context) error {
	free, cheap, err := h.ModelService.GetFilteredModels()
	if err != nil {
		slog.Error("Failed to fetch models", "error", err)
		return SendOpenAIError(c, http.StatusInternalServerError, "Failed to fetch models from OpenRouter", "api_error")
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"free":  free,
		"cheap": cheap,
	})
}

// HealthCheck simple ping
// @Summary Health Check
// @Tags system
// @Success 200 {string} string "OniRoute Online"
// @Router /ping [get]
func (h *ProxyHandler) HealthCheck(c echo.Context) error {
	return c.String(http.StatusOK, "OniRoute is Online! 👹")
}

// GetFallbacks returns the live fallback chains for chat and embeddings
// @Summary Get Live Fallback Chains
// @Description Real-time visibility into who is currently "on duty" for each category
// @Tags models
// @Produce json
// @Success 200 {object} SwaggerFallbackResponse
// @Router /v1/models/fallbacks [get]
func (h *ProxyHandler) GetFallbacks(c echo.Context) error {
	// Embedding Fallbacks
	embAuto, _ := h.ModelService.GetEmbeddingFallbacks("auto")
	embFree, _ := h.ModelService.GetEmbeddingFallbacks("free")
	embCheap, _ := h.ModelService.GetEmbeddingFallbacks("cheap")

	// Chat Fallbacks (using 8k context as standard baseline for debug)
	chatAuto, _ := h.ModelService.GetAutoFallbacks(8000)
	chatFree, _ := h.ModelService.GetFreeFallbacks(8000)
	chatCheap, _ := h.ModelService.GetCheapFallbacks(8000)

	return c.JSON(http.StatusOK, map[string]interface{}{
		"embeddings": map[string]interface{}{
			"free":  embFree.Free,
			"cheap": embCheap.Cheap,
			"auto":  embAuto,
		},
		"chat": map[string]interface{}{
			"free":  chatFree,
			"cheap": chatCheap,
			"auto":  chatAuto,
		},
		"system": map[string]interface{}{
			"max_price_limit":           h.Config.PricePer1M,
			"max_embedding_price_limit": h.Config.PriceEmbeddingPer1M,
			"max_fallbacks":             h.Config.MaxFallbackModels,
		},
	})
}

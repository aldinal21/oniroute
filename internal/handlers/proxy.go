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

	var modelsToTry []string
	var errFetch error

	switch req.Model {
	case "auto":
		modelsToTry, errFetch = h.ModelService.GetAutoFallbacks(estimatedTokens)
	case "free":
		modelsToTry, errFetch = h.ModelService.GetFreeFallbacks(estimatedTokens)
	case "cheap":
		modelsToTry, errFetch = h.ModelService.GetCheapFallbacks(estimatedTokens)
	default:
		// Jika model custom, coba 1 kali saja tanpa loop fallback
		modelsToTry = []string{req.Model}
	}

	if errFetch != nil {
		slog.Error("Failed to fetch models", "error", errFetch)
		return SendOpenAIError(c, http.StatusInternalServerError, "Failed to fetch model list from provider", "api_error")
	}

	if len(modelsToTry) == 0 {
		slog.Warn("No fallback models found", "est_tokens", estimatedTokens)
		return SendOpenAIError(c, http.StatusBadRequest, "Prompt is too large for any available models", "invalid_request_error")
	}

	slog.Info("Starting fallback loop", "models_count", len(modelsToTry), "targets", modelsToTry)

	// Pastikan URL menyertakan /v1 sesuai dengan rute masuk klien
	targetURL := baseURL + "/v1/chat/completions"
	client := &http.Client{Timeout: 60 * time.Second} // Max 60 detik per request

	for i, modelID := range modelsToTry {
		req.Model = modelID
		newBody, _ := json.Marshal(&req)

		proxyReq, _ := http.NewRequest(http.MethodPost, targetURL, bytes.NewBuffer(newBody))
		proxyReq.Header.Set("Content-Type", "application/json")
		proxyReq.Header.Set("Authorization", "Bearer "+apiKey)
		proxyReq.Header.Set("HTTP-Referer", "https://onimono.com")
		proxyReq.Header.Set("X-Title", "OniRoute Gateway")

		slog.Info(fmt.Sprintf("Trying model [%d/%d]: %s", i+1, len(modelsToTry), modelID))
		
		resp, err := client.Do(proxyReq)
		if err != nil {
			slog.Warn("Request failed (network)", "model", modelID, "error", err)
			continue // Coba model berikutnya
		}

		// Jika status 200 OK (Berhasil)
		if resp.StatusCode == http.StatusOK {
			defer resp.Body.Close()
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
				return nil // Berhenti loop, berhasil
			}
			return err
		}

		// Jika kena Rate Limit atau Error dari hulu, baca log lalu lanjut loop
		errBody, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		
		errStr := string(errBody)
		slog.Warn("Request rejected by upstream", "model", modelID, "status", resp.StatusCode, "response", errStr)

		// OPSI 3: Context-Aware Fallback
		// Jika error karena context length, kita beri tanda di log agar user/admin tau
		// Loop akan otomatis mencoba model berikutnya yang mungkin punya context lebih besar
		if containsContextError(errStr) {
			slog.Info("Context length exceeded for model, trying next model in fallback list...", "failed_model", modelID)
			// Lanjut ke iterasi berikutnya (model berikutnya di modelsToTry)
			continue
		}
	}

	return SendOpenAIError(c, http.StatusBadGateway, "All fallback models failed or prompt too long for all candidates", "api_error")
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

	var modelsToTry []string
	
	// Map aliases
	modelAliases := map[string]string{
		"oni-embedding-cheap":    "cheap",
		"oni-embedding-free":     "free",
		"text-embedding-ada-002": "openai/text-embedding-3-small",
	}

	requestedModel := req.Model
	if alias, exists := modelAliases[requestedModel]; exists {
		if alias == "cheap" || alias == "free" {
			requestedModel = alias
		} else {
			modelsToTry = []string{alias}
		}
	}

	if len(modelsToTry) == 0 {
		if requestedModel == "auto" || requestedModel == "free" || requestedModel == "cheap" {
			modelsToTry, _ = h.ModelService.GetEmbeddingFallbacks(requestedModel)
		} else {
			modelsToTry = []string{requestedModel}
		}
	}

	if len(modelsToTry) == 0 {
		modelsToTry = []string{"openai/text-embedding-3-small"}
	}

	// Batasi jumlah fallback sesuai .env (MAX_FALLBACK_MODELS)
	if len(modelsToTry) > h.Config.MaxFallbackModels {
		modelsToTry = modelsToTry[:h.Config.MaxFallbackModels]
	}

	slog.Info("Starting embedding fallback loop", "models", modelsToTry, "requested_dim", targetDim)

	client := &http.Client{Timeout: 30 * time.Second}
	targetURL := selected.BaseURL + "/v1/embeddings"

	for i, modelID := range modelsToTry {
		req.Model = modelID
		req.Dimensions = targetDim // Kirim ke provider (beberapa model support ini)
		
		newBody, _ := json.Marshal(req)
		proxyReq, _ := http.NewRequest(http.MethodPost, targetURL, bytes.NewBuffer(newBody))
		proxyReq.Header.Set("Content-Type", "application/json")
		proxyReq.Header.Set("Authorization", "Bearer "+selected.APIKey)
		
		slog.Info(fmt.Sprintf("Trying embedding model [%d/%d]: %s", i+1, len(modelsToTry), modelID))
		resp, err := client.Do(proxyReq)
		if err != nil {
			slog.Warn("Embedding request failed (network)", "model", modelID, "error", err)
			continue
		}

		if resp.StatusCode != http.StatusOK {
			errBody, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			slog.Warn("Upstream embedding error", "model", modelID, "status", resp.StatusCode, "body", string(errBody))
			continue
		}

		// Decode untuk QC & Truncation
		var embResp domain.EmbeddingResponse
		if err := json.NewDecoder(resp.Body).Decode(&embResp); err != nil {
			resp.Body.Close()
			continue
		}
		resp.Body.Close()

		// --- QUALITY CONTROL (QC) ---
		if len(embResp.Data) == 0 || len(embResp.Data[0].Embedding) == 0 {
			slog.Warn("QC Failed: Empty embedding data", "model", modelID)
			continue
		}

		// Check for NaN/Inf (Basic QC)
		hasInvalid := false
		for _, data := range embResp.Data {
			for _, val := range data.Embedding {
				if val != val { // Is NaN
					hasInvalid = true; break
				}
			}
			if hasInvalid { break }
		}
		if hasInvalid {
			slog.Warn("QC Failed: NaN detected in embedding", "model", modelID)
			continue
		}

		// --- DYNAMIC TRUNCATION ---
		for j := range embResp.Data {
			if len(embResp.Data[j].Embedding) > targetDim {
				embResp.Data[j].Embedding = embResp.Data[j].Embedding[:targetDim]
			}
		}

		// Berhasil!
		slog.Info("Embedding success", "model", modelID, "dim", len(embResp.Data[0].Embedding))
		return c.JSON(http.StatusOK, embResp)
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

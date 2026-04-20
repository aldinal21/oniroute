package domain

import (
	"encoding/json"
)

// OpenRouterModel merepresentasikan data mentah dari provider
type OpenRouterModel struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Created       int64  `json:"created"`
	ContextLength int    `json:"context_length"`
	Architecture  struct {
		Modality         string   `json:"modality"`
		OutputModalities []string `json:"output_modalities"`
	} `json:"architecture"`
	Pricing struct {
		Prompt     string `json:"prompt"`
		Completion string `json:"completion"`
	} `json:"pricing"`
}

// IsTextModel mengecek apakah model adalah model teks murni
func (m OpenRouterModel) IsTextModel() bool {
	if m.Architecture.Modality == "" {
		return true
	}
	for _, om := range m.Architecture.OutputModalities {
		if om == "audio" || om == "image" {
			return false
		}
	}
	hasTextOutput := false
	for _, om := range m.Architecture.OutputModalities {
		if om == "text" {
			hasTextOutput = true
			break
		}
	}
	return hasTextOutput
}

// IsEmbeddingModel mengecek apakah model adalah model embedding
func (m OpenRouterModel) IsEmbeddingModel() bool {
	// Di OpenRouter, embedding models biasanya tidak punya 'text' di output_modalities
	// Tapi punya modality 'text' di input. Cara termudah adalah cek ID-nya.
	// Kita bisa kembangkan ini nanti jika OpenRouter memberikan flag khusus.
	return m.Architecture.Modality == "text" && len(m.Architecture.OutputModalities) == 0
}

// EmbeddingsRequest adalah struktur request standar OpenAI untuk embeddings
type EmbeddingsRequest struct {
	Model      string      `json:"model"`
	Input      interface{} `json:"input"`      // Bisa string atau array of string
	Dimensions int         `json:"dimensions"` // Opsional, didukung OpenAI & Qwen
}

// EmbeddingData adalah satu item vektor dalam respons
type EmbeddingData struct {
	Object    string    `json:"object"`
	Embedding []float64 `json:"embedding"`
	Index     int       `json:"index"`
}

// EmbeddingResponse adalah struktur respons standar OpenAI untuk embeddings
type EmbeddingResponse struct {
	Object string          `json:"object"`
	Data   []EmbeddingData `json:"data"`
	Model  string          `json:"model"`
	Usage  Usage           `json:"usage"`
}

// Message adalah satu pesan dalam percakapan chat
type Message struct {
	Role    string `json:"role" example:"user"`
	Content string `json:"content" example:"Halo, Kamu Siapa?"`
	Name    string `json:"name,omitempty"`
}

// ChatCompletionRequest adalah struktur request standar OpenAI.
// Implementasi custom marshal/unmarshal digunakan untuk menjaga field JSON yang tidak terdefinisi (future-proof).
type ChatCompletionRequest struct {
	Model    string        `json:"model,omitempty" example:"auto"`
	Messages []interface{} `json:"messages,omitempty" swaggertype:"array,object"`
	Stream   *bool         `json:"stream,omitempty" example:"false"`

	// Menyimpan sisa payload yang tidak dipetakan ke struct
	UnknownFields map[string]interface{} `json:"-"`
}

// SwaggerChatRequest digunakan HANYA untuk tampilan dokumentasi antarmuka Swagger (agar ada template rapi)
type SwaggerChatRequest struct {
	Model    string    `json:"model" example:"auto"`
	Messages []Message `json:"messages"`
	Stream   bool      `json:"stream" example:"false"`
}

// SwaggerEmbeddingsRequest digunakan HANYA untuk tampilan dokumentasi antarmuka Swagger
type SwaggerEmbeddingsRequest struct {
	Model      string `json:"model" example:"auto" enums:"auto,free,cheap"`
	Input      string `json:"input" example:"Teks yang ingin diubah menjadi vektor embedding"`
	Dimensions int    `json:"dimensions" example:"1024" validate:"required"`
}

// UnmarshalJSON custom unmarshaler untuk menjaga tipe data asli sekaligus menangkap unmapped properties
func (c *ChatCompletionRequest) UnmarshalJSON(data []byte) error {
	// Alias untuk menghindari rekursi tak terbatas
	type Alias ChatCompletionRequest
	aux := &struct{ *Alias }{Alias: (*Alias)(c)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	// Tangkap semua field ke dalam map
	if err := json.Unmarshal(data, &c.UnknownFields); err != nil {
		return err
	}

	// Hapus field yang sudah dipetakan ke struct agar tidak redundan saat re-marshal
	delete(c.UnknownFields, "model")
	delete(c.UnknownFields, "messages")
	delete(c.UnknownFields, "stream")

	return nil
}

// MarshalJSON custom marshaler untuk menggabungkan field struct dan unknown fields
func (c *ChatCompletionRequest) MarshalJSON() ([]byte, error) {
	type Alias ChatCompletionRequest
	aux := &struct{ *Alias }{Alias: (*Alias)(c)}

	// Marshal struct ke JSON
	b, err := json.Marshal(aux)
	if err != nil {
		return nil, err
	}

	// Unmarshal lagi ke map untuk menggabungkan dengan field yang tidak diketahui
	var m map[string]interface{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}

	for k, v := range c.UnknownFields {
		m[k] = v
	}

	return json.Marshal(m)
}

// ChatCompletionChoice adalah satu pilihan jawaban dari AI
type ChatCompletionChoice struct {
	Index        int         `json:"index"`
	Message      Message     `json:"message"`
	FinishReason interface{} `json:"finish_reason"` // Kadang null
}

// Usage merepresentasikan penggunaan token
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// ChatCompletionResponse adalah struktur response standar OpenAI
type ChatCompletionResponse struct {
	ID      string                 `json:"id"`
	Object  string                 `json:"object"`
	Created int64                  `json:"created"`
	Model   string                 `json:"model"`
	Choices []ChatCompletionChoice `json:"choices"`
	Usage   Usage                  `json:"usage"`
}

// OpenAIErrorFormat digunakan untuk standarisasi pesan error (agar aplikasi client tidak bingung)
type OpenAIErrorFormat struct {
	Error struct {
		Message string      `json:"message"`
		Type    string      `json:"type"`
		Param   interface{} `json:"param,omitempty"`
		Code    interface{} `json:"code,omitempty"`
	} `json:"error"`
}

// ModelListResponse untuk endpoint /v1/models
type ModelListResponse struct {
	Object string      `json:"object"`
	Data   []ModelItem `json:"data"`
}

type ModelItem struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
	Name    string `json:"name,omitempty"`
}

// ModelRepository adalah interface untuk berinteraksi dengan OpenRouter API
type ModelRepository interface {
	FetchAll() ([]OpenRouterModel, error)
}

// ModelService adalah interface untuk logika bisnis model management
type ModelService interface {
	GetFilteredModels() (free []OpenRouterModel, cheap []OpenRouterModel, err error)
	GetAutoFallbacks(minContextLength int) ([]string, error)
	GetFreeFallbacks(minContextLength int) ([]string, error)
	GetCheapFallbacks(minContextLength int) ([]string, error)
	GetEmbeddingFallbacks(category string) ([]string, error)
}

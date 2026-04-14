# OniRoute Gateway - Project Context for Gemini

Welcome! If you are reading this in a new session, this file contains the foundational knowledge and architectural mandates for the **OniRoute** project.

## 1. Project Overview
**OniRoute** is a high-performance, stateless AI Proxy Gateway written in **Go** using the **Echo** web framework. 
Its primary purpose is to act as a "Man-in-the-Middle" between AI client applications (like TypingMind, Cursor, LibreChat) and backend AI providers (specifically **OpenRouter** and **Groq**). 

Crucially, OniRoute is **100% OpenAI-compatible**. Clients interact with it exactly as they would with the official OpenAI API (`/v1/chat/completions`, `/v1/models`, `/v1/embeddings`).

## 2. Core Architecture & Features
*   **Stateless / Real-Time Fetching:** OniRoute does NOT use background workers or cron jobs to cache models. When a user requests a virtual model (e.g., `auto`), OniRoute fetches the latest pricing and availability from OpenRouter *on-the-fly* (real-time) to ensure 100% accuracy.
*   **Smart Virtual Models (Routing):**
    *   `auto`: Dynamically selects the best Free models and a backup Cheap model based on the user's prompt size.
    *   `free`: Selects only models that cost $0.
    *   `cheap`: Selects models under the user-defined `MAX_PRICE_PER_1M` budget.
*   **Custom Fallback Loop (Bypassing Limits):** OpenRouter has a hard limit of 3 models in its `models` array. OniRoute bypasses this by handling fallbacks internally. It sends requests one-by-one using the standard `model` field. If a model fails (e.g., 502, rate limit), OniRoute intercepts the error and tries the next model in the fallback array (up to `MAX_FALLBACK_MODELS`).
*   **Context Window Filtering:** Before assigning fallback models, OniRoute estimates the prompt's token size (`len(body)/4 * 1.2`). It immediately discards fallback models whose `context_length` is too small to handle the prompt, preventing upstream `Context Length Exceeded` errors.
*   **Future-Proof JSON Handling:** The `ChatCompletionRequest` struct in `internal/domain/models.go` uses a custom `UnmarshalJSON` and `MarshalJSON` implementation. Any unknown or new parameters sent by the client (like `top_p`, `presence_penalty`, `tools`) are safely captured in an `UnknownFields` map and re-marshaled perfectly.
*   **Telegram Notifications:** If the user sets `MAX_PRICE_PER_1M >= 1.0`, the system automatically sends a warning to a configured Telegram bot on startup.
*   **Standardized Errors:** All errors returned to the client are formatted to strictly match the OpenAI JSON error format (`{"error": {"message": "...", "type": "..."}}`) to prevent strict clients from freezing.

## 3. Directory Structure
*   `cmd/api/main.go`: The entry point. Handles Dependency Injection and Graceful Shutdown configuration.
*   `cmd/api/server.go`: Contains the `Server` struct. Responsible for Echo HTTP routes and middleware setup.
*   `internal/config/`: Loads variables from `.env` and sets defaults.
*   `internal/domain/`: Core data structures (`models.go`) and interface contracts. Includes Swagger-specific dummy structs for clean API documentation.
*   `internal/repository/openrouter/`: Contains the custom HTTP client (with retry/backoff logic) to fetch raw models from OpenRouter.
*   `internal/service/`: Contains `model_service.go`. Houses the business logic for scoring, sorting, and selecting fallbacks based on budget and context length.
*   `internal/handlers/`: Contains `proxy.go`. Parses the request, generates fallbacks, and executes the custom fallback loop or standard reverse proxy.
*   `docs/`: Auto-generated Swagger documentation.

## 4. Development Mandates
*   **DO NOT re-introduce background workers** for model caching unless explicitly requested. The real-time fetch design is intentional.
*   When editing domain models that are exposed via Swagger, remember that `[]interface{}` breaks `swaggo`. Use the dedicated `SwaggerChatRequest` or `SwaggerEmbeddingsRequest` dummy structs in `models.go` for the `@Param body` annotations in handlers.
*   Always use the `SendOpenAIError` utility function in `internal/handlers/proxy.go` when returning errors to ensure client compatibility.
*   The `.env` file should never be committed. Always update `.env.example` if new configuration parameters are added.

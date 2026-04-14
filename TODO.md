# OniRoute Roadmap & TODO

## 🚀 MVP (Current Status: Stable)
- [x] Echo Framework Integration.
- [x] OpenRouter Proxy with API Key Injection.
- [x] Smart Model Filtering (5 Free + 5 Cheap).
- [x] OpenAI Compatible Endpoints (`/v1/chat/completions`, `/v1/models`).
- [x] Model Aliasing (`auto`, `free`, `cheap`).
- [x] Automatic Fallback (Max 3 models for OpenRouter).
- [x] Swagger Documentation.
- [x] Configurable via `.env` (`MODEL_LIMIT`).

## 🛠️ Upcoming Features (Next Steps)
- [ ] **Gemini Direct Provider**: Integrasi langsung dengan Google AI Studio untuk latensi lebih rendah.
- [ ] **Cross-Provider Failover**: Jika OpenRouter error, otomatis coba kirim ke Gemini Direct.
- [ ] **Advanced Filtering**: Filter model berdasarkan `context_length` (misal: hanya ambil model > 32k context).
- [ ] **Authentication**: Tambahkan API Key khusus untuk OniRoute agar tidak sembarang orang bisa nge-proxy lewat server Anda.
- [ ] **Streaming Support**: Pastikan proxy menangani `stream: true` dengan sempurna (SSE).
- [ ] **Analytics/Logging**: Dashboard sederhana untuk melihat berapa token yang sudah dihemat lewat model gratis.

## 🐛 Known Issues
- [ ] OpenRouter 'models' array limit (Fixed to 3 items).

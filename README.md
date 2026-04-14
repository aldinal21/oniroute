# 👹 OniRoute: Smart AI Proxy Gateway

OniRoute adalah API Gateway/Proxy berkinerja tinggi yang dibangun dengan **Go** dan **Echo Framework**. Dirancang khusus untuk mengoptimalkan penggunaan AI model dari berbagai provider (fokus utama: **OpenRouter**) dengan mengutamakan efisiensi biaya tanpa mengorbankan keandalan.

OniRoute secara otomatis mencari, memfilter, dan melakukan *fallback* ke model-model gratis atau murah terbaru sehingga Anda selalu mendapatkan harga terbaik secara transparan.

---

## ✨ Fitur Utama

- **🚀 OpenAI Compatible**: Gunakan OniRoute di aplikasi apa pun yang mendukung OpenAI SDK (TypingMind, OpenWebUI, LibreChat, dll).
- **💰 Cost-Efficiency First**: Secara otomatis mendeteksi model dengan harga $0 (Free) dan model ekonomis (< $0.3 per 1M token).
- **🔄 Smart Fallback (Anti-Gagal)**: Fitur `auto` mengirimkan hingga 3 model sekaligus ke OpenRouter. Jika model utama sibuk, OpenRouter otomatis beralih ke model cadangan.
- **📅 Always Fresh**: Background fetcher memperbarui daftar model setiap jam untuk memastikan Anda menggunakan model terbaru yang rilis di pasaran.
- **🛠️ Zero Configuration Client**: Cukup set model ke `auto`, OniRoute yang menentukan kombinasi model terbaik untuk Anda.
- **📜 Swagger Documentation**: Dokumentasi API interaktif bawaan untuk pengujian yang mudah.
- **🛡️ Secure API Key Injection**: API Key utama Anda aman di server; klien hanya perlu terhubung ke OniRoute.

---

## 🛠️ Persyaratan Sistem

- **Go**: v1.22 atau lebih baru.
- **API Key**: OpenRouter API Key (Dapatkan di [openrouter.ai](https://openrouter.ai)).
- **Make**: Untuk menjalankan perintah otomasi Makefile.

---

## 🚀 Instalasi & Persiapan

1. **Clone Repositori**
   ```bash
   git clone https://github.com/username/oniroute.git
   cd oniroute
   ```

2. **Konfigurasi Environment**
   Buat file `.env` di direktori akar:
   ```env
   PORT=8080
   OPENROUTER_API_KEY=your_openrouter_key_here
   MODEL_LIMIT=10
   ```

3. **Install Dependensi**
   ```bash
   make tidy
   ```

4. **Generate Dokumentasi Swagger**
   ```bash
   make swagger
   ```

5. **Jalankan Server**
   ```bash
   make run
   ```

---

## 📖 Cara Penggunaan

### 1. Endpoint Utama (OpenAI Style)
Arahkan Base URL aplikasi Anda ke `http://localhost:8080/v1`.

| Model Virtual | Deskripsi |
| :--- | :--- |
| `auto` | **(Rekomendasi)** Menggunakan 2 Model Gratis + 1 Model Murah terbaru sebagai fallback. |
| `free` | Menggunakan hingga 3 Model Gratis terbaru sebagai fallback. |
| `cheap` | Menggunakan hingga 3 Model Murah (<$0.3/1M) terbaru sebagai fallback. |

### 2. Contoh Request (CURL)
```bash
curl http://localhost:8080/v1/chat/completions \
  -H "Content-Type: application/json" \
  -d '{
    "model": "auto",
    "messages": [{"role": "user", "content": "Halo, berikan tips hemat biaya AI!"}]
  }'
```

### 3. Cek Daftar Model Pilihan
Untuk melihat model apa saja yang sedang masuk dalam radar OniRoute:
```bash
curl http://localhost:8080/v1/models
```

---

## 📊 Dokumentasi API (Swagger)

Setelah server berjalan, akses dokumentasi interaktif di:
👉 **[http://localhost:8080/swagger/index.html](http://localhost:8080/swagger/index.html)**

---

## 📂 Struktur Proyek

- `cmd/api/`: Entry point aplikasi.
- `internal/handlers/`: Logika proxy, aliasing model, dan HTTP handlers.
- `internal/models/`: Logika background fetcher, filtering harga, dan tipe data OpenAI.
- `internal/config/`: Manajemen konfigurasi `.env`.
- `docs/`: File Swagger yang di-generate otomatis.

---

## 🗺️ Roadmap Ke Depan
- [ ] Integrasi langsung **Google Gemini Direct** (AI Studio).
- [ ] Failover antar provider (OpenRouter -> Gemini).
- [ ] Filter berdasarkan *Context Length*.
- [ ] Sistem Autentikasi API Key untuk akses OniRoute.

---

## 👹 Kenapa OniRoute?
OniRoute lahir dari kebutuhan untuk menggunakan AI model secara intensif tanpa harus terus-menerus memantau rilis model baru yang gratis atau murah. Dengan OniRoute, Anda cukup **"Set and Forget"**.

---
*Developed with ❤️ for the AI Community.*

# Golang Blog API (`golang-blog-api`)

Backend REST API untuk demo Blog & Observability (Grafana, Beyla, Alloy) menggunakan **Go**, **PostgreSQL** (artikel/posts), dan **MongoDB** (komentar & page-view analytics).

## Local Development (Docker Compose)

Wajib dijalankan menggunakan Docker Compose agar environment sama persis dengan production:

```bash
cp .env.example .env
docker compose up --build
```

API tersedia di `http://localhost:8080`:
- `GET /health` — Healthcheck Postgres & MongoDB
- `GET /api/posts` — List semua artikel (Postgres)
- `POST /api/posts` — Buat artikel baru (Postgres)
- `GET /api/posts/{id}` — Detail artikel, increment view count & list komentar (Postgres + MongoDB)
- `POST /api/posts/{id}/comments` — Tambah komentar (MongoDB)

## CI/CD (GitHub Actions)

Saat push ke branch `development`, `testing`, `staging`, atau `master`:
1. Menjalankan `go vet` dan `go build`.
2. Build & push Docker image ke `ghcr.io/<owner>/<repo>` dengan tag terpisah per environment agar tidak bentrok:
   - `development` → `:development` dan `:vYYYY.MM.DD-<short-sha>-development`
   - `testing` → `:testing` dan `:vYYYY.MM.DD-<short-sha>-testing`
   - `staging` → `:staging` dan `:vYYYY.MM.DD-<short-sha>-staging`
   - `master` (`production`) → `:latest`, `:production`, dan `:vYYYY.MM.DD-<short-sha>`
3. Membuat Git Tag dan GitHub Release otomatis (non-`master` ditandai sebagai prerelease).

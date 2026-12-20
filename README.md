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

Workflow dipisah per environment di `.github/workflows/` dan berjalan otomatis saat `push` (langsung build & push Docker image, dengan `cancel-in-progress: true`):

| Branch | Environment | Workflow | Docker Image Tags (`ghcr.io/<owner>/golang-blog-api`) | GitHub Release |
| :--- | :--- | :--- | :--- | :--- |
| `development` | `development` | `.github/workflows/development.yaml` | `:development`, `:development-<ddmmyy>-<shortsha>` | - |
| `testing` | `testing` | `.github/workflows/testing.yaml` | `:testing`, `:testing-<ddmmyy>-<shortsha>` | - |
| `staging` | `staging` | `.github/workflows/staging.yaml` | `:staging`, `:staging-<ddmmyy>-<shortsha>` | - |
| `master` | `production` | `.github/workflows/production.yaml` | `:production`, `:production-<ddmmyy>-<shortsha>`, `:latest` | `production-<ddmmyy>-<shortsha>` |

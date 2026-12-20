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

Workflow dipisah per environment (`cicd-{env}.yaml`) dan per scope kualitas/keamanan (`scan-{scope}.yaml`) di `.github/workflows/`. Keempat scan (`scan-sonarqube.yaml`, `scan-secret.yaml`, `scan-dependency.yaml`, `scan-iac.yaml`) berjalan paralel pada Pull Request (`scan-pr.yaml`), lalu digabung menjadi satu laporan terpadu oleh `scan-report.yaml`. Workflow `cicd-{env}.yaml` pada `push` langsung menjalankan build/push/release tanpa mengulang scan (gunakan branch protection wajib PR + status check scan di GitHub):

| Branch | Environment | Workflow | Docker Image Tags (`ghcr.io/<owner>/golang-blog-api`) | GitHub Release |
| :--- | :--- | :--- | :--- | :--- |
| `development` | `development` | `.github/workflows/cicd-development.yaml` | `:development`, `:development-<ddmmyy>-<shortsha>` | - |
| `testing` | `testing` | `.github/workflows/cicd-testing.yaml` | `:testing`, `:testing-<ddmmyy>-<shortsha>` | - |
| `staging` | `staging` | `.github/workflows/cicd-staging.yaml` | `:staging`, `:staging-<ddmmyy>-<shortsha>` | - |
| `master` | `production` | `.github/workflows/cicd-production.yaml` | `:production`, `:production-<ddmmyy>-<shortsha>`, `:latest` | `production-<ddmmyy>-<shortsha>` |

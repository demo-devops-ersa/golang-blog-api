# Golang Blog API (`golang-blog-api`)

Backend REST API untuk demo Blog & Observability (Grafana, Beyla, Alloy) menggunakan **Go** dan **MongoDB** (menyimpan artikel/posts, counters, komentar, serta page-view analytics).

API ini menjadi *single source of truth* untuk:
- **Public Blog (`vuejs-blog`)**: `*-blog.exportweb.app`
- **CMS Admin (`nextjs-blog`)**: `*-cms.exportweb.app`
- **Backend API (`golang-blog-api`)**: `*-api.exportweb.app`

(`*` = `dev` untuk branch `development`, `test` untuk branch `testing`).

## Local Development (Docker Compose)

Wajib dijalankan menggunakan Docker Compose agar environment sama persis dengan production:

```bash
cp .env.example .env
docker compose up --build
```

API tersedia di `http://localhost:8080`:
- `GET /health` — Healthcheck MongoDB
- `GET /api/posts` — List semua artikel (MongoDB)
- `POST /api/posts` — Buat artikel baru (MongoDB, opsional `X-Admin-Key`)
- `GET /api/posts/{id}` — Detail artikel, increment view count & list komentar (MongoDB)
- `PUT /api/posts/{id}` — Update artikel (MongoDB, opsional `X-Admin-Key`)
- `DELETE /api/posts/{id}` — Hapus artikel + komentar/views terkait (opsional `X-Admin-Key`)
- `POST /api/posts/{id}/comments` — Tambah komentar (MongoDB)
- `GET /api/admin/status` — Cek status migrasi & jumlah data
- `POST /api/admin/migrate` — Jalankan migrasi collection & index MongoDB secara eksplisit (opsional `X-Admin-Key`)
- `POST /api/admin/seed` — Jalankan seeder MongoDB secara eksplisit (opsional `X-Admin-Key`)

## Database Migration & Seeding (Tidak Auto-Run)

Server API **tidak** menjalankan migrasi maupun seeding secara otomatis saat startup. Anda dapat menjalankannya melalui **CLI (`cmd`)** atau lewat tombol di **halaman admin `nextjs-blog`**.

### Cara 1: Via CLI / Terminal (`cmd`)

**Lokal (Go CLI):**
```bash
go run . migrate
go run . seed
# atau sekaligus:
go run . migrate-and-seed
```

**Docker Compose:**
```bash
docker compose exec api /app/server migrate
docker compose exec api /app/server seed
# atau sekaligus:
docker compose exec api /app/server migrate-and-seed
```

**Kubernetes / ArgoCD (`kubectl exec`):**
```bash
kubectl exec -n <namespace> deploy/golang-blog-api -- /app/server migrate
kubectl exec -n <namespace> deploy/golang-blog-api -- /app/server seed
```

### Cara 2: Via Halaman Admin (`nextjs-blog`)

1. Buka CMS Admin (`http://localhost:3000` atau `https://dev-cms.exportweb.app` / `https://test-cms.exportweb.app`).
2. Pada panel **Database Administration**, klik **Run Migration** terlebih dahulu untuk membuat index & mencatat `schema_migrations` di MongoDB.
3. Setelah status berubah menjadi **Migrated**, klik **Run Seeder** untuk mengisi data awal (idempotent).

## Environment Variables & Integrasi Domain

| Variable | Keterangan | Default |
| :--- | :--- | :--- |
| `PORT` | Port HTTP server | `8080` |
| `APP_ENV` | `development` (`dev`), `testing` (`test`), atau `local` | `local` |
| `MONGO_URI` | Connection string MongoDB | `mongodb://mongo:27017` |
| `MONGO_DB` | Nama database MongoDB | `blog` |
| `CORS_ALLOWED_ORIGINS` | Comma-separated origins. Jika kosong saat `APP_ENV=development\|testing`, otomatis mengizinkan `https://<env>-blog.exportweb.app` & `https://<env>-cms.exportweb.app` | `*` (local) |
| `ADMIN_API_KEY` | Opsional. Jika diset, endpoint write/admin wajib menyertakan header `X-Admin-Key` | `""` |

## CI/CD (GitHub Actions)

Workflow dipisah per environment (`cicd-{env}.yaml`) dan per scope kualitas/keamanan (`scan-{scope}.yaml`) di `.github/workflows/`. Keempat scan (`scan-sonarqube.yaml`, `scan-secret.yaml`, `scan-dependency.yaml`, `scan-iac.yaml`) berjalan paralel pada Pull Request (`scan-pr.yaml`), lalu digabung menjadi satu laporan terpadu oleh `scan-report.yaml`. Workflow `cicd-{env}.yaml` pada `push` langsung menjalankan build/push/release tanpa mengulang scan (gunakan branch protection wajib PR + status check scan di GitHub):

| Branch | Environment | Workflow | Docker Image Tags (`ghcr.io/<owner>/golang-blog-api`) | GitHub Release |
| :--- | :--- | :--- | :--- | :--- |
| `development` | `development` | `.github/workflows/cicd-development.yaml` | `:development`, `:development-<ddmmyy>-<shortsha>` | - |
| `testing` | `testing` | `.github/workflows/cicd-testing.yaml` | `:testing`, `:testing-<ddmmyy>-<shortsha>` | - |
| `staging` | `staging` | `.github/workflows/cicd-staging.yaml` | `:staging`, `:staging-<ddmmyy>-<shortsha>` | - |
| `master` | `production` | `.github/workflows/cicd-production.yaml` | `:production`, `:production-<ddmmyy>-<shortsha>`, `:latest` | `production-<ddmmyy>-<shortsha>` |

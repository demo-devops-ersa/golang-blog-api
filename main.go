package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "github.com/lib/pq"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type Post struct {
	ID        int       `json:"id"`
	Title     string    `json:"title"`
	Slug      string    `json:"slug"`
	Content   string    `json:"content"`
	Author    string    `json:"author"`
	CreatedAt time.Time `json:"created_at"`
}

type Comment struct {
	ID        primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	PostID    int                `bson:"post_id" json:"post_id"`
	Author    string             `bson:"author" json:"author"`
	Body      string             `bson:"body" json:"body"`
	CreatedAt time.Time          `bson:"created_at" json:"created_at"`
}

type PostDetailResponse struct {
	Post     Post      `json:"post"`
	Views    int64     `json:"views"`
	Comments []Comment `json:"comments"`
}

type Server struct {
	pg    *sql.DB
	mongo *mongo.Database
	log   *slog.Logger
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	port := getEnv("PORT", "8080")
	pgDSN := getEnv("POSTGRES_DSN", "postgres://postgres:postgres@postgres:5432/blog?sslmode=disable")
	mongoURI := getEnv("MONGO_URI", "mongodb://mongo:27017")
	mongoDBName := getEnv("MONGO_DB", "blog_analytics")

	pgDB, err := connectPostgres(pgDSN)
	if err != nil {
		logger.Error("failed to connect postgres", "error", err)
		os.Exit(1)
	}
	defer pgDB.Close()

	if err := initPostgresSchema(pgDB); err != nil {
		logger.Error("failed to init postgres schema", "error", err)
		os.Exit(1)
	}

	mongoClient, err := connectMongo(mongoURI)
	if err != nil {
		logger.Error("failed to connect mongodb", "error", err)
		os.Exit(1)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = mongoClient.Disconnect(ctx)
	}()

	srv := &Server{
		pg:    pgDB,
		mongo: mongoClient.Database(mongoDBName),
		log:   logger,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", srv.handleHealth)
	mux.HandleFunc("GET /api/posts", srv.handleListPosts)
	mux.HandleFunc("POST /api/posts", srv.handleCreatePost)
	mux.HandleFunc("GET /api/posts/{id}", srv.handleGetPost)
	mux.HandleFunc("POST /api/posts/{id}/comments", srv.handleCreateComment)

	handler := srv.corsMiddleware(srv.loggingMiddleware(mux))

	httpServer := &http.Server{
		Addr:         ":" + port,
		Handler:      handler,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	go func() {
		logger.Info("starting golang-blog-api", "port", port)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	logger.Info("shutting down server")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)
}

func connectPostgres(dsn string) (*sql.DB, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	for i := 0; i < 10; i++ {
		if err = db.Ping(); err == nil {
			return db, nil
		}
		time.Sleep(2 * time.Second)
	}
	return nil, err
}

func initPostgresSchema(db *sql.DB) error {
	query := `
	CREATE TABLE IF NOT EXISTS posts (
		id SERIAL PRIMARY KEY,
		title TEXT NOT NULL,
		slug TEXT NOT NULL UNIQUE,
		content TEXT NOT NULL,
		author TEXT NOT NULL DEFAULT 'Admin',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);`
	if _, err := db.Exec(query); err != nil {
		return err
	}

	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM posts").Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		seed := `
		INSERT INTO posts (title, slug, content, author) VALUES
		('Getting Started with Kubernetes Observability', 'k8s-observability', 'Grafana Beyla and Alloy make eBPF-based tracing effortless across Go and Node.js services.', 'Platform Team'),
		('Building Multi-Database Services with Go', 'multi-db-go', 'Using PostgreSQL for relational blog posts and MongoDB for high-throughput comments and page view analytics.', 'Backend Team');`
		_, err := db.Exec(seed)
		return err
	}
	return nil
}

func connectMongo(uri string) (*mongo.Client, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		return nil, err
	}
	if err := client.Ping(ctx, nil); err != nil {
		return nil, err
	}
	return client, nil
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	pgStatus := "ok"
	if err := s.pg.PingContext(ctx); err != nil {
		pgStatus = err.Error()
	}
	mongoStatus := "ok"
	if err := s.mongo.Client().Ping(ctx, nil); err != nil {
		mongoStatus = err.Error()
	}

	statusCode := http.StatusOK
	if pgStatus != "ok" || mongoStatus != "ok" {
		statusCode = http.StatusServiceUnavailable
	}

	writeJSON(w, statusCode, map[string]any{
		"status":   map[bool]string{true: "healthy", false: "degraded"}[statusCode == http.StatusOK],
		"postgres": pgStatus,
		"mongodb":  mongoStatus,
	})
}

func (s *Server) handleListPosts(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pg.QueryContext(r.Context(), "SELECT id, title, slug, content, author, created_at FROM posts ORDER BY created_at DESC")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()

	posts := []Post{}
	for rows.Next() {
		var p Post
		if err := rows.Scan(&p.ID, &p.Title, &p.Slug, &p.Content, &p.Author, &p.CreatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		posts = append(posts, p)
	}
	writeJSON(w, http.StatusOK, posts)
}

func (s *Server) handleCreatePost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title   string `json:"title"`
		Content string `json:"content"`
		Author  string `json:"author"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json payload")
		return
	}
	if strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Content) == "" {
		writeError(w, http.StatusBadRequest, "title and content are required")
		return
	}
	if strings.TrimSpace(req.Author) == "" {
		req.Author = "Anonymous"
	}
	slug := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(req.Title), " ", "-")) + "-" + strconv.FormatInt(time.Now().Unix(), 10)

	var p Post
	err := s.pg.QueryRowContext(
		r.Context(),
		"INSERT INTO posts (title, slug, content, author) VALUES ($1, $2, $3, $4) RETURNING id, title, slug, content, author, created_at",
		req.Title, slug, req.Content, req.Author,
	).Scan(&p.ID, &p.Title, &p.Slug, &p.Content, &p.Author, &p.CreatedAt)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handleGetPost(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid post id")
		return
	}

	var p Post
	err = s.pg.QueryRowContext(
		r.Context(),
		"SELECT id, title, slug, content, author, created_at FROM posts WHERE id = $1",
		id,
	).Scan(&p.ID, &p.Title, &p.Slug, &p.Content, &p.Author, &p.CreatedAt)
	if err == sql.ErrNoRows {
		writeError(w, http.StatusNotFound, "post not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Increment view counter in MongoDB
	viewsColl := s.mongo.Collection("page_views")
	var viewDoc struct {
		Views int64 `bson:"views"`
	}
	opts := options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)
	_ = viewsColl.FindOneAndUpdate(
		r.Context(),
		bson.M{"post_id": id},
		bson.M{"$inc": bson.M{"views": 1}},
		opts,
	).Decode(&viewDoc)

	// Fetch comments from MongoDB
	comments := []Comment{}
	cursor, err := s.mongo.Collection("comments").Find(
		r.Context(),
		bson.M{"post_id": id},
		options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}),
	)
	if err == nil {
		defer cursor.Close(r.Context())
		_ = cursor.All(r.Context(), &comments)
	}

	writeJSON(w, http.StatusOK, PostDetailResponse{
		Post:     p,
		Views:    viewDoc.Views,
		Comments: comments,
	})
}

func (s *Server) handleCreateComment(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid post id")
		return
	}

	var req struct {
		Author string `json:"author"`
		Body   string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json payload")
		return
	}
	if strings.TrimSpace(req.Body) == "" {
		writeError(w, http.StatusBadRequest, "comment body is required")
		return
	}
	if strings.TrimSpace(req.Author) == "" {
		req.Author = "Guest"
	}

	comment := Comment{
		ID:        primitive.NewObjectID(),
		PostID:    id,
		Author:    req.Author,
		Body:      req.Body,
		CreatedAt: time.Now().UTC(),
	}
	if _, err := s.mongo.Collection("comments").InsertOne(r.Context(), comment); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, comment)
}

func (s *Server) loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &responseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		s.log.Info("http_request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rw.status,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type responseWriter struct {
	http.ResponseWriter
	status int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.status = code
	rw.ResponseWriter.WriteHeader(code)
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func getEnv(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

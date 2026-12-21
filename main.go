package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type Post struct {
	ID        int       `bson:"id" json:"id"`
	Title     string    `bson:"title" json:"title"`
	Slug      string    `bson:"slug" json:"slug"`
	Content   string    `bson:"content" json:"content"`
	Author    string    `bson:"author" json:"author"`
	CreatedAt time.Time `bson:"created_at" json:"created_at"`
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
	mongo          *mongo.Database
	log            *slog.Logger
	appEnv         string
	adminAPIKey    string
	allowedOrigins []string
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = strings.ToLower(strings.TrimSpace(os.Args[1]))
	}

	port := getEnv("PORT", "8080")
	mongoURI := getEnv("MONGO_URI", "mongodb://mongo:27017")
	mongoDBName := getEnv("MONGO_DB", "blog")
	appEnv := normalizeEnv(getEnv("APP_ENV", ""))
	adminAPIKey := os.Getenv("ADMIN_API_KEY")
	allowedOrigins := resolveAllowedOrigins(appEnv, os.Getenv("CORS_ALLOWED_ORIGINS"))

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
	mongoDB := mongoClient.Database(mongoDBName)

	switch cmd {
	case "migrate":
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		applied, err := runMigrations(ctx, mongoDB)
		if err != nil {
			logger.Error("migration failed", "error", err)
			os.Exit(1)
		}
		logger.Info("migration completed", "applied", applied)
		return
	case "seed":
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		inserted, err := runSeed(ctx, mongoDB)
		if err != nil {
			logger.Error("seeding failed", "error", err)
			os.Exit(1)
		}
		logger.Info("seeding completed", "inserted_posts", inserted)
		return
	case "migrate-and-seed":
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		applied, err := runMigrations(ctx, mongoDB)
		if err != nil {
			logger.Error("migration failed", "error", err)
			os.Exit(1)
		}
		inserted, err := runSeed(ctx, mongoDB)
		if err != nil {
			logger.Error("seeding failed", "error", err)
			os.Exit(1)
		}
		logger.Info("migrate-and-seed completed", "applied", applied, "inserted_posts", inserted)
		return
	case "serve":
		// Continue to start HTTP server (no auto-migration or auto-seeding)
	default:
		logger.Error("unknown command; use 'serve', 'migrate', 'seed', or 'migrate-and-seed'", "cmd", cmd)
		os.Exit(1)
	}

	srv := &Server{
		mongo:          mongoDB,
		log:            logger,
		appEnv:         appEnv,
		adminAPIKey:    adminAPIKey,
		allowedOrigins: allowedOrigins,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", srv.handleHealth)
	mux.HandleFunc("GET /api/posts", srv.handleListPosts)
	mux.HandleFunc("POST /api/posts", srv.requireAdmin(srv.handleCreatePost))
	mux.HandleFunc("GET /api/posts/{id}", srv.handleGetPost)
	mux.HandleFunc("PUT /api/posts/{id}", srv.requireAdmin(srv.handleUpdatePost))
	mux.HandleFunc("DELETE /api/posts/{id}", srv.requireAdmin(srv.handleDeletePost))
	mux.HandleFunc("POST /api/posts/{id}/comments", srv.handleCreateComment)
	mux.HandleFunc("GET /api/admin/status", srv.handleAdminStatus)
	mux.HandleFunc("POST /api/admin/migrate", srv.requireAdmin(srv.handleAdminMigrate))
	mux.HandleFunc("POST /api/admin/seed", srv.requireAdmin(srv.handleAdminSeed))

	handler := srv.corsMiddleware(srv.loggingMiddleware(mux))

	httpServer := &http.Server{
		Addr:         ":" + port,
		Handler:      handler,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	go func() {
		logger.Info("starting golang-blog-api", "port", port, "env", appEnv, "mongo_db", mongoDBName, "allowed_origins", allowedOrigins)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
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

func normalizeEnv(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "development", "dev":
		return "dev"
	case "testing", "test":
		return "test"
	case "production", "prod":
		return "prod"
	default:
		return "local"
	}
}

func resolveAllowedOrigins(appEnv, raw string) []string {
	if strings.TrimSpace(raw) != "" {
		parts := strings.Split(raw, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if appEnv == "dev" || appEnv == "test" {
		return []string{
			"https://" + appEnv + "-blog.exportweb.app",
			"https://" + appEnv + "-cms.exportweb.app",
			"http://localhost:3000",
			"http://localhost:8081",
		}
	}
	return []string{"*"}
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

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.adminAPIKey != "" {
			provided := r.Header.Get("X-Admin-Key")
			if subtle.ConstantTimeCompare([]byte(provided), []byte(s.adminAPIKey)) != 1 {
				writeError(w, http.StatusUnauthorized, "unauthorized: invalid or missing X-Admin-Key")
				return
			}
		}
		next(w, r)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	mongoStatus := "ok"
	if err := s.mongo.Client().Ping(ctx, nil); err != nil {
		mongoStatus = err.Error()
	}

	statusCode := http.StatusOK
	if mongoStatus != "ok" {
		statusCode = http.StatusServiceUnavailable
	}

	writeJSON(w, statusCode, map[string]any{
		"status":  map[bool]string{true: "healthy", false: "degraded"}[statusCode == http.StatusOK],
		"env":     s.appEnv,
		"mongodb": mongoStatus,
	})
}

func (s *Server) handleAdminStatus(w http.ResponseWriter, r *http.Request) {
	migrated, err := isMigrated(r.Context(), s.mongo)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var postCount int64
	if migrated {
		postCount, _ = s.mongo.Collection("posts").CountDocuments(r.Context(), bson.M{})
	}
	commentCount, _ := s.mongo.Collection("comments").CountDocuments(r.Context(), bson.M{})

	writeJSON(w, http.StatusOK, map[string]any{
		"env":             s.appEnv,
		"database":        "mongodb",
		"migrated":        migrated,
		"post_count":      postCount,
		"comment_count":   commentCount,
		"admin_key_set":   s.adminAPIKey != "",
		"allowed_origins": s.allowedOrigins,
	})
}

func (s *Server) handleAdminMigrate(w http.ResponseWriter, r *http.Request) {
	applied, err := runMigrations(r.Context(), s.mongo)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":             "ok",
		"applied_migrations": applied,
		"message":            "MongoDB migration completed successfully",
	})
}

func (s *Server) handleAdminSeed(w http.ResponseWriter, r *http.Request) {
	inserted, err := runSeed(r.Context(), s.mongo)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, ErrNotMigrated) {
			status = http.StatusPreconditionFailed
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"inserted_posts": inserted,
		"message":        "MongoDB seeding completed successfully",
	})
}

func (s *Server) handleListPosts(w http.ResponseWriter, r *http.Request) {
	migrated, err := isMigrated(r.Context(), s.mongo)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !migrated {
		writeError(w, http.StatusServiceUnavailable, "database not migrated yet: run migration via CLI or CMS admin page")
		return
	}

	cursor, err := s.mongo.Collection("posts").Find(
		r.Context(),
		bson.M{},
		options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}),
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer cursor.Close(r.Context())

	posts := []Post{}
	if err := cursor.All(r.Context(), &posts); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, posts)
}

func (s *Server) handleCreatePost(w http.ResponseWriter, r *http.Request) {
	migrated, err := isMigrated(r.Context(), s.mongo)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !migrated {
		writeError(w, http.StatusServiceUnavailable, "database not migrated yet: run migration via CLI or CMS admin page")
		return
	}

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

	id, err := nextPostID(r.Context(), s.mongo)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	slug := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(req.Title), " ", "-")) + "-" + strconv.FormatInt(time.Now().Unix(), 10)
	p := Post{
		ID:        id,
		Title:     strings.TrimSpace(req.Title),
		Slug:      slug,
		Content:   strings.TrimSpace(req.Content),
		Author:    strings.TrimSpace(req.Author),
		CreatedAt: time.Now().UTC(),
	}

	if _, err := s.mongo.Collection("posts").InsertOne(r.Context(), p); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handleUpdatePost(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid post id")
		return
	}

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

	var p Post
	opts := options.FindOneAndUpdate().SetReturnDocument(options.After)
	err = s.mongo.Collection("posts").FindOneAndUpdate(
		r.Context(),
		bson.M{"id": id},
		bson.M{"$set": bson.M{
			"title":   strings.TrimSpace(req.Title),
			"content": strings.TrimSpace(req.Content),
			"author":  strings.TrimSpace(req.Author),
		}},
		opts,
	).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		writeError(w, http.StatusNotFound, "post not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleDeletePost(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid post id")
		return
	}

	res, err := s.mongo.Collection("posts").DeleteOne(r.Context(), bson.M{"id": id})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if res.DeletedCount == 0 {
		writeError(w, http.StatusNotFound, "post not found")
		return
	}

	_, _ = s.mongo.Collection("comments").DeleteMany(r.Context(), bson.M{"post_id": id})
	_, _ = s.mongo.Collection("page_views").DeleteMany(r.Context(), bson.M{"post_id": id})

	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func (s *Server) handleGetPost(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid post id")
		return
	}

	var p Post
	err = s.mongo.Collection("posts").FindOne(r.Context(), bson.M{"id": id}).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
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
		origin := r.Header.Get("Origin")
		allowOrigin := ""
		for _, allowed := range s.allowedOrigins {
			if allowed == "*" {
				allowOrigin = "*"
				break
			}
			if origin != "" && strings.EqualFold(origin, allowed) {
				allowOrigin = origin
				break
			}
		}
		if allowOrigin != "" {
			w.Header().Set("Access-Control-Allow-Origin", allowOrigin)
			if allowOrigin != "*" {
				w.Header().Set("Vary", "Origin")
			}
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Admin-Key")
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

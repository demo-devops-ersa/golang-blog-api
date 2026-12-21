package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

var ErrNotMigrated = errors.New("database not migrated: run 'migrate' first")

const initialMigrationID = "001_create_blog_collections_and_indexes"

// runMigrations applies idempotent MongoDB collections and indexes.
func runMigrations(ctx context.Context, mongoDB *mongo.Database) ([]string, error) {
	migrationsColl := mongoDB.Collection("schema_migrations")
	count, err := migrationsColl.CountDocuments(ctx, bson.M{"_id": initialMigrationID})
	if err != nil {
		return nil, fmt.Errorf("check schema_migrations: %w", err)
	}
	if count > 0 {
		return nil, nil
	}

	// Ensure posts indexes (unique numeric id, unique slug, created_at sort)
	if _, err := mongoDB.Collection("posts").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "id", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		{
			Keys:    bson.D{{Key: "slug", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		{
			Keys: bson.D{{Key: "created_at", Value: -1}},
		},
	}); err != nil {
		return nil, fmt.Errorf("create posts indexes: %w", err)
	}

	// Ensure comments index
	if _, err := mongoDB.Collection("comments").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "post_id", Value: 1}, {Key: "created_at", Value: -1}},
	}); err != nil {
		return nil, fmt.Errorf("create comments index: %w", err)
	}

	// Ensure page_views unique index
	if _, err := mongoDB.Collection("page_views").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "post_id", Value: 1}},
		Options: options.Index().SetUnique(true),
	}); err != nil {
		return nil, fmt.Errorf("create page_views index: %w", err)
	}

	if _, err := migrationsColl.InsertOne(ctx, bson.M{
		"_id":        initialMigrationID,
		"applied_at": time.Now().UTC(),
	}); err != nil {
		return nil, fmt.Errorf("record migration: %w", err)
	}

	return []string{initialMigrationID}, nil
}

// isMigrated checks whether the initial MongoDB migration has been applied.
func isMigrated(ctx context.Context, mongoDB *mongo.Database) (bool, error) {
	count, err := mongoDB.Collection("schema_migrations").CountDocuments(ctx, bson.M{"_id": initialMigrationID})
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// nextPostID atomically increments and returns the next integer post ID.
func nextPostID(ctx context.Context, mongoDB *mongo.Database) (int, error) {
	var res struct {
		Seq int `bson:"seq"`
	}
	opts := options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)
	err := mongoDB.Collection("counters").FindOneAndUpdate(
		ctx,
		bson.M{"_id": "posts"},
		bson.M{"$inc": bson.M{"seq": 1}},
		opts,
	).Decode(&res)
	if err != nil {
		return 0, err
	}
	return res.Seq, nil
}

// runSeed inserts idempotent sample posts and initial comments into MongoDB.
func runSeed(ctx context.Context, mongoDB *mongo.Database) (int64, error) {
	migrated, err := isMigrated(ctx, mongoDB)
	if err != nil {
		return 0, fmt.Errorf("check migration status: %w", err)
	}
	if !migrated {
		return 0, ErrNotMigrated
	}

	samplePosts := []struct {
		Title   string
		Slug    string
		Content string
		Author  string
	}{
		{
			Title:   "Getting Started with Kubernetes Observability",
			Slug:    "k8s-observability",
			Content: "Grafana Beyla and Alloy make eBPF-based tracing effortless across Go and Node.js services.",
			Author:  "Platform Team",
		},
		{
			Title:   "Building High-Throughput Blog Services with Go and MongoDB",
			Slug:    "go-mongodb-blog",
			Content: "Using MongoDB as a unified document store for blog posts, comments, and real-time page view analytics.",
			Author:  "Backend Team",
		},
		{
			Title:   "Integrating Next.js CMS, Vue.js Blog, and Go API",
			Slug:    "fullstack-blog-integration",
			Content: "Next.js serves as the CMS admin panel, Vue.js serves the public reader experience, and Golang Blog API powers everything on MongoDB.",
			Author:  "Editorial Team",
		},
	}

	postsColl := mongoDB.Collection("posts")
	var inserted int64
	var firstPostID int

	for _, sp := range samplePosts {
		var existing Post
		err := postsColl.FindOne(ctx, bson.M{"slug": sp.Slug}).Decode(&existing)
		if err == nil {
			if firstPostID == 0 {
				firstPostID = existing.ID
			}
			continue
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return inserted, fmt.Errorf("check post %s: %w", sp.Slug, err)
		}

		id, err := nextPostID(ctx, mongoDB)
		if err != nil {
			return inserted, fmt.Errorf("allocate post id: %w", err)
		}
		post := Post{
			ID:        id,
			Title:     sp.Title,
			Slug:      sp.Slug,
			Content:   sp.Content,
			Author:    sp.Author,
			CreatedAt: time.Now().UTC(),
		}
		if _, err := postsColl.InsertOne(ctx, post); err != nil {
			return inserted, fmt.Errorf("seed post %s: %w", sp.Slug, err)
		}
		if firstPostID == 0 {
			firstPostID = id
		}
		inserted++
	}

	if firstPostID > 0 {
		commentCount, err := mongoDB.Collection("comments").CountDocuments(ctx, bson.M{})
		if err == nil && commentCount == 0 {
			_, _ = mongoDB.Collection("comments").InsertOne(ctx, Comment{
				ID:        primitive.NewObjectID(),
				PostID:    firstPostID,
				Author:    "Platform Team",
				Body:      "Welcome to the integrated blog! Posts, comments, and views are all stored in MongoDB.",
				CreatedAt: time.Now().UTC(),
			})
		}
	}

	return inserted, nil
}

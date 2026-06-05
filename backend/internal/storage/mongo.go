package storage

import (
	"context"
	"fmt"
	"time"

	"review-platform/backend/internal/domain"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type MongoStore struct {
	client     *mongo.Client
	collection *mongo.Collection
}

func NewMongoStore(ctx context.Context, uri, database string) (*MongoStore, error) {
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		return nil, fmt.Errorf("connect mongo: %w", err)
	}
	if err := client.Ping(ctx, nil); err != nil {
		return nil, fmt.Errorf("ping mongo: %w", err)
	}
	return &MongoStore{
		client:     client,
		collection: client.Database(database).Collection("reviews"),
	}, nil
}

func (s *MongoStore) Close(ctx context.Context) error {
	if err := s.client.Disconnect(ctx); err != nil {
		return fmt.Errorf("disconnect mongo: %w", err)
	}
	return nil
}

func (s *MongoStore) CreateReview(ctx context.Context, review domain.Review) error {
	if _, err := s.collection.InsertOne(ctx, review); err != nil {
		return fmt.Errorf("insert review: %w", err)
	}
	return nil
}

func (s *MongoStore) ListReviews(ctx context.Context) ([]domain.Review, error) {
	cursor, err := s.collection.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("find reviews: %w", err)
	}
	defer cursor.Close(ctx)

	reviews := make([]domain.Review, 0)
	if err := cursor.All(ctx, &reviews); err != nil {
		return nil, fmt.Errorf("decode reviews: %w", err)
	}
	return reviews, nil
}

func (s *MongoStore) ListActiveReviews(ctx context.Context) ([]domain.Review, error) {
	activeStatuses := []domain.ReviewStatus{
		domain.ReviewStatusQueued,
		domain.ReviewStatusRunning,
		domain.ReviewStatusCloning,
		domain.ReviewStatusFetchingBase,
		domain.ReviewStatusDiffing,
		domain.ReviewStatusReviewing,
	}
	cursor, err := s.collection.Find(ctx, bson.M{"status": bson.M{"$in": activeStatuses}}, options.Find().SetSort(bson.D{{Key: "created_at", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find active reviews: %w", err)
	}
	defer cursor.Close(ctx)

	reviews := make([]domain.Review, 0)
	if err := cursor.All(ctx, &reviews); err != nil {
		return nil, fmt.Errorf("decode active reviews: %w", err)
	}
	return reviews, nil
}

func (s *MongoStore) GetReview(ctx context.Context, id string) (domain.Review, error) {
	var review domain.Review
	if err := s.collection.FindOne(ctx, bson.M{"_id": id}).Decode(&review); err != nil {
		return domain.Review{}, fmt.Errorf("find review: %w", err)
	}
	return review, nil
}

func (s *MongoStore) MarkStatus(ctx context.Context, id string, status domain.ReviewStatus) error {
	return s.update(ctx, id, bson.M{"status": status, "updated_at": time.Now().UTC()})
}

func (s *MongoStore) AppendRunnerLog(ctx context.Context, id, entry string) error {
	if _, err := s.collection.UpdateOne(ctx, bson.M{"_id": id}, bson.M{
		"$push": bson.M{"runner_log": entry},
		"$set":  bson.M{"updated_at": time.Now().UTC()},
	}); err != nil {
		return fmt.Errorf("append runner log: %w", err)
	}
	return nil
}

func (s *MongoStore) MarkDone(ctx context.Context, id, report string) error {
	now := time.Now().UTC()
	return s.update(ctx, id, bson.M{
		"status":       domain.ReviewStatusDone,
		"report_md":    report,
		"updated_at":   now,
		"completed_at": now,
		"error":        "",
	})
}

func (s *MongoStore) MarkFailed(ctx context.Context, id, message string) error {
	now := time.Now().UTC()
	return s.update(ctx, id, bson.M{
		"status":       domain.ReviewStatusFailed,
		"error":        message,
		"updated_at":   now,
		"completed_at": now,
	})
}

func (s *MongoStore) update(ctx context.Context, id string, set bson.M) error {
	if _, err := s.collection.UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": set}); err != nil {
		return fmt.Errorf("update review: %w", err)
	}
	return nil
}

package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"review-platform/backend/internal/domain"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

var ErrNoQueuedReview = errors.New("no queued review")
var ErrReviewNotCancellable = errors.New("review is not cancellable")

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

func (s *MongoStore) ListCompletedBefore(ctx context.Context, before time.Time) ([]domain.Review, error) {
	cursor, err := s.collection.Find(ctx, bson.M{
		"status": bson.M{"$in": []domain.ReviewStatus{
			domain.ReviewStatusDone,
			domain.ReviewStatusFailed,
			domain.ReviewStatusCancelled,
		}},
		"updated_at": bson.M{"$lt": before},
	})
	if err != nil {
		return nil, fmt.Errorf("find completed reviews: %w", err)
	}
	defer cursor.Close(ctx)

	reviews := make([]domain.Review, 0)
	if err := cursor.All(ctx, &reviews); err != nil {
		return nil, fmt.Errorf("decode completed reviews: %w", err)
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

func (s *MongoStore) ClaimNextReview(ctx context.Context, workerID string, staleBefore time.Time) (domain.Review, error) {
	activeStatuses := []domain.ReviewStatus{
		domain.ReviewStatusRunning,
		domain.ReviewStatusCloning,
		domain.ReviewStatusFetchingBase,
		domain.ReviewStatusDiffing,
		domain.ReviewStatusReviewing,
	}
	now := time.Now().UTC()
	filter := bson.M{
		"$or": bson.A{
			bson.M{"status": domain.ReviewStatusQueued},
			bson.M{
				"status": bson.M{"$in": activeStatuses},
				"$or": bson.A{
					bson.M{"locked_at": bson.M{"$lt": staleBefore}},
					bson.M{"locked_at": bson.M{"$exists": false}},
				},
			},
		},
	}
	update := bson.M{
		"$set": bson.M{
			"status":     domain.ReviewStatusRunning,
			"locked_by":  workerID,
			"locked_at":  now,
			"updated_at": now,
		},
		"$inc": bson.M{"attempts": 1},
	}

	var review domain.Review
	err := s.collection.FindOneAndUpdate(
		ctx,
		filter,
		update,
		options.FindOneAndUpdate().SetSort(bson.D{{Key: "created_at", Value: 1}}).SetReturnDocument(options.After),
	).Decode(&review)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return domain.Review{}, ErrNoQueuedReview
	}
	if err != nil {
		return domain.Review{}, fmt.Errorf("claim next review: %w", err)
	}
	return review, nil
}

func (s *MongoStore) GetReview(ctx context.Context, id string) (domain.Review, error) {
	var review domain.Review
	if err := s.collection.FindOne(ctx, bson.M{"_id": id}).Decode(&review); err != nil {
		return domain.Review{}, fmt.Errorf("find review: %w", err)
	}
	return review, nil
}

func (s *MongoStore) DeleteReview(ctx context.Context, id string) error {
	if _, err := s.collection.DeleteOne(ctx, bson.M{"_id": id}); err != nil {
		return fmt.Errorf("delete review: %w", err)
	}
	return nil
}

func (s *MongoStore) MarkStatus(ctx context.Context, id string, status domain.ReviewStatus) error {
	return s.update(ctx, id, bson.M{"status": status, "updated_at": time.Now().UTC()})
}

func (s *MongoStore) CancelReview(ctx context.Context, id string) error {
	now := time.Now().UTC()
	filter := bson.M{
		"_id": id,
		"status": bson.M{"$in": []domain.ReviewStatus{
			domain.ReviewStatusQueued,
			domain.ReviewStatusRunning,
			domain.ReviewStatusCloning,
			domain.ReviewStatusFetchingBase,
			domain.ReviewStatusDiffing,
			domain.ReviewStatusReviewing,
		}},
	}
	result, err := s.collection.UpdateOne(ctx, filter, bson.M{
		"$set": bson.M{
			"status":       domain.ReviewStatusCancelled,
			"updated_at":   now,
			"completed_at": now,
			"error":        "",
		},
		"$unset": bson.M{"locked_by": "", "locked_at": ""},
		"$push":  bson.M{"runner_log": "Cancellation requested."},
	})
	if err != nil {
		return fmt.Errorf("cancel review: %w", err)
	}
	if result.MatchedCount == 0 {
		return ErrReviewNotCancellable
	}
	return nil
}

func (s *MongoStore) RefreshLock(ctx context.Context, id, workerID string) error {
	now := time.Now().UTC()
	if _, err := s.collection.UpdateOne(ctx, bson.M{"_id": id, "locked_by": workerID}, bson.M{
		"$set": bson.M{"locked_at": now, "updated_at": now},
	}); err != nil {
		return fmt.Errorf("refresh review lock: %w", err)
	}
	return nil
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
	if _, err := s.collection.UpdateOne(ctx, bson.M{"_id": id}, bson.M{
		"$set": bson.M{
			"status":       domain.ReviewStatusDone,
			"report_md":    report,
			"updated_at":   now,
			"completed_at": now,
			"error":        "",
		},
		"$unset": bson.M{"locked_by": "", "locked_at": ""},
	}); err != nil {
		return fmt.Errorf("mark review done: %w", err)
	}
	return nil
}

func (s *MongoStore) MarkFailed(ctx context.Context, id, message string) error {
	now := time.Now().UTC()
	if _, err := s.collection.UpdateOne(ctx, bson.M{"_id": id}, bson.M{
		"$set": bson.M{
			"status":       domain.ReviewStatusFailed,
			"error":        message,
			"updated_at":   now,
			"completed_at": now,
		},
		"$unset": bson.M{"locked_by": "", "locked_at": ""},
	}); err != nil {
		return fmt.Errorf("mark review failed: %w", err)
	}
	return nil
}

func (s *MongoStore) update(ctx context.Context, id string, set bson.M) error {
	if _, err := s.collection.UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": set}); err != nil {
		return fmt.Errorf("update review: %w", err)
	}
	return nil
}

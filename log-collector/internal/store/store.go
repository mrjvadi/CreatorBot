package store

import (
	"context"
	"errors"
	"regexp"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"

	"github.com/mrjvadi/creatorbot/shared/pkg/ports"
)

const (
	collLogs   = "log_entries"
	collTopics = "log_topics"
	collStatus = "log_status_dashboard"
)

// statusDashboardID تنها _id ای که در collStatus استفاده می‌شود — این
// کالکشن همیشه دقیقاً صفر یا یک سند دارد (singleton).
const statusDashboardID = "main"

// Store لایه‌ی دسترسی MongoDB این سرویس.
type Store struct {
	db ports.DocumentStore
}

func New(db ports.DocumentStore) *Store { return &Store{db: db} }

// EnsureIndexes ایندکس‌های لازم برای کوئری سریع را می‌سازد — صدا زدن این در
// startup ایمن است (اگر از قبل باشند، خطا نادیده گرفته می‌شود).
// EnsureIndexes reports the first failure instead of swallowing it.
// No TTL index here: retention is an owner decision (LAW-MONITOR-01).
func (s *Store) EnsureIndexes(ctx context.Context) error {
	for _, ix := range []struct {
		coll   string
		keys   bson.D
		unique bool
	}{
		{collLogs, bson.D{{Key: "timestamp", Value: -1}}, false},
		{collLogs, bson.D{{Key: "service", Value: 1}, {Key: "timestamp", Value: -1}}, false},
		{collLogs, bson.D{{Key: "level", Value: 1}, {Key: "timestamp", Value: -1}}, false},
		{collTopics, bson.D{{Key: "service", Value: 1}}, true},
	} {
		if err := s.db.Collection(ix.coll).CreateIndex(ctx, ix.keys, ix.unique); err != nil {
			return err
		}
	}
	return nil
}

// Ping is the real readiness probe for /health.
func (s *Store) Ping(ctx context.Context) error { return s.db.Ping(ctx) }

func (s *Store) SaveLog(ctx context.Context, e *LogEntry) error {
	e.ReceivedAt = time.Now()
	_, err := s.db.Collection(collLogs).InsertOne(ctx, e)
	return err
}

// QueryFilter پارامترهای کوئری لاگ‌ها — همه اختیاری‌اند.
type QueryFilter struct {
	Service string
	Level   string
	Query   string // جست‌وجوی متنی در message (regex، case-insensitive)
	From    *time.Time
	To      *time.Time
	Limit   int64
	Skip    int64
}

// QueryLogs لاگ‌ها را بر اساس فیلتر برمی‌گرداند، جدیدترین اول.
func (s *Store) QueryLogs(ctx context.Context, f QueryFilter) ([]LogEntry, error) {
	filter := bson.M{}
	if f.Service != "" {
		filter["service"] = f.Service
	}
	if f.Level != "" {
		filter["level"] = f.Level
	}
	if f.Query != "" {
		// User text is a literal search, never a raw regex (ReDoS / scan).
		filter["message"] = bson.M{"$regex": regexp.QuoteMeta(f.Query), "$options": "i"}
	}
	if f.From != nil || f.To != nil {
		ts := bson.M{}
		if f.From != nil {
			ts["$gte"] = *f.From
		}
		if f.To != nil {
			ts["$lte"] = *f.To
		}
		filter["timestamp"] = ts
	}

	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	skip := f.Skip
	if skip < 0 {
		skip = 0
	}
	if skip > 10000 {
		skip = 10000
	}

	results := []LogEntry{}
	err := s.db.Collection(collLogs).Find(ctx, filter, &results,
		ports.WithLimit(limit),
		ports.WithSkip(skip),
		ports.WithSort(bson.D{{Key: "timestamp", Value: -1}}),
	)
	return results, err
}

// GetTopicID شناسه‌ی topic تلگرام یک سرویس را برمی‌گرداند (اگر قبلاً ساخته شده).
// GetTopicID distinguishes "no mapping" from a real store failure, so a
// transient Mongo outage never creates a duplicate topic.
func (s *Store) GetTopicID(ctx context.Context, service string) (int, bool, error) {
	var m TopicMapping
	err := s.db.Collection(collTopics).FindOne(ctx, bson.M{"service": service}, &m)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return m.MessageThreadID, true, nil
}

// SaveTopicID نگاشت سرویس→topic را ذخیره می‌کند.
func (s *Store) SaveTopicID(ctx context.Context, service string, threadID int) error {
	if _, ok, err := s.GetTopicID(ctx, service); err != nil {
		return err
	} else if ok {
		return s.db.Collection(collTopics).UpdateOne(ctx,
			bson.M{"service": service}, bson.M{"$set": bson.M{"message_thread_id": threadID}})
	}
	_, err := s.db.Collection(collTopics).InsertOne(ctx, TopicMapping{Service: service, MessageThreadID: threadID})
	return err
}

// GetStatusDashboard وضعیتِ ذخیره‌شده‌ی پیامِ داشبورد را برمی‌گرداند (اگر
// قبلاً ساخته شده).
func (s *Store) GetStatusDashboard(ctx context.Context) (StatusDashboard, bool, error) {
	var d StatusDashboard
	err := s.db.Collection(collStatus).FindOne(ctx, bson.M{"_id": statusDashboardID}, &d)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return StatusDashboard{}, false, nil
		}
		return StatusDashboard{}, false, err
	}
	return d, true, nil
}

// SaveStatusDashboard topic/message_id پیامِ داشبورد را ذخیره می‌کند —
// اولین‌بار insert، بعدها update (چون Collection این پکیج متدِ upsert ندارد).
func (s *Store) SaveStatusDashboard(ctx context.Context, d StatusDashboard) error {
	d.ID = statusDashboardID
	if _, exists, err := s.GetStatusDashboard(ctx); err != nil {
		return err
	} else if exists {
		return s.db.Collection(collStatus).UpdateOne(ctx, bson.M{"_id": statusDashboardID}, bson.M{"$set": bson.M{
			"message_thread_id": d.MessageThreadID,
			"message_id":        d.MessageID,
		}})
	}
	_, err := s.db.Collection(collStatus).InsertOne(ctx, d)
	return err
}

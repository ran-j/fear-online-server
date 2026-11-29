package repositories

import (
	"context"
	"errors"
	"sort"
	"sync"

	"go-service-template/internal/models"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type MailRepository interface {
	Insert(ctx context.Context, mail models.Mail) error
	Find(ctx context.Context, id uint64) (models.Mail, bool, error)
	Save(ctx context.Context, mail models.Mail) error
	// Inbox lists mail addressed to steamID that the receiver kept, newest first.
	Inbox(ctx context.Context, steamID string, gift bool) ([]models.Mail, error)
	// Outbox lists mail steamID sent and kept, newest first.
	Outbox(ctx context.Context, steamID string, gift bool) ([]models.Mail, error)
}

type MongoMailRepository struct{ collection *mongo.Collection }

func NewMongoMailRepository(collection *mongo.Collection) *MongoMailRepository {
	return &MongoMailRepository{collection: collection}
}

func (r *MongoMailRepository) Insert(ctx context.Context, mail models.Mail) error {
	_, err := r.collection.InsertOne(ctx, mail)
	return err
}

func (r *MongoMailRepository) Find(ctx context.Context, id uint64) (models.Mail, bool, error) {
	var mail models.Mail
	err := r.collection.FindOne(ctx, bson.M{"_id": id}).Decode(&mail)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return models.Mail{}, false, nil
	}
	return mail, err == nil, err
}

func (r *MongoMailRepository) Save(ctx context.Context, mail models.Mail) error {
	_, err := r.collection.ReplaceOne(ctx, bson.M{"_id": mail.ID}, mail)
	return err
}

func (r *MongoMailRepository) list(ctx context.Context, filter bson.M) ([]models.Mail, error) {
	cursor, err := r.collection.Find(ctx, filter, options.Find().SetSort(bson.M{"sent_at": -1}).SetLimit(200))
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var out []models.Mail
	return out, cursor.All(ctx, &out)
}

func (r *MongoMailRepository) Inbox(ctx context.Context, steamID string, gift bool) ([]models.Mail, error) {
	return r.list(ctx, bson.M{"to_id": steamID, "gift": gift, "receiver_deleted": false})
}

func (r *MongoMailRepository) Outbox(ctx context.Context, steamID string, gift bool) ([]models.Mail, error) {
	return r.list(ctx, bson.M{"from_id": steamID, "gift": gift, "sender_deleted": false})
}

type MemoryMailRepository struct {
	mu   sync.Mutex
	mail map[uint64]models.Mail
}

func NewMemoryMailRepository() *MemoryMailRepository {
	return &MemoryMailRepository{mail: make(map[uint64]models.Mail)}
}

func (r *MemoryMailRepository) Insert(_ context.Context, mail models.Mail) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.mail[mail.ID] = mail
	return nil
}

func (r *MemoryMailRepository) Find(_ context.Context, id uint64) (models.Mail, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	mail, ok := r.mail[id]
	return mail, ok, nil
}

func (r *MemoryMailRepository) Save(_ context.Context, mail models.Mail) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.mail[mail.ID] = mail
	return nil
}

func (r *MemoryMailRepository) filter(keep func(models.Mail) bool) []models.Mail {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []models.Mail
	for _, mail := range r.mail {
		if keep(mail) {
			out = append(out, mail)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SentAt.After(out[j].SentAt) })
	return out
}

func (r *MemoryMailRepository) Inbox(_ context.Context, steamID string, gift bool) ([]models.Mail, error) {
	return r.filter(func(m models.Mail) bool { return m.ToID == steamID && m.Gift == gift && !m.ReceiverDeleted }), nil
}

func (r *MemoryMailRepository) Outbox(_ context.Context, steamID string, gift bool) ([]models.Mail, error) {
	return r.filter(func(m models.Mail) bool { return m.FromID == steamID && m.Gift == gift && !m.SenderDeleted }), nil
}

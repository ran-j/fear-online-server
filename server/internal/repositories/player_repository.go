package repositories

import (
	"context"
	"errors"
	"strings"
	"time"

	"go-service-template/internal/models"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// ErrAlreadyExists is returned by Create when the SteamID is already taken (a concurrent login won the race).
var ErrAlreadyExists = errors.New("player already exists")

// ErrNameTaken is returned by Create and SetName when another account already
// has the name. Names are unique ignoring case.
var ErrNameTaken = errors.New("player name already taken")

// nameCollation compares names ignoring case ("Raven" == "raven"). The unique
// index and every lookup by name use it, so they agree on what a duplicate is.
var nameCollation = &options.Collation{Locale: "en", Strength: 2}

const nameIndexName = "name_unique_ci"

// isNameConflict tells a duplicate name apart from a duplicate _id.
func isNameConflict(err error) bool {
	return mongo.IsDuplicateKeyError(err) && strings.Contains(err.Error(), nameIndexName)
}

type PlayerRepository interface {
	Find(ctx context.Context, steamID string) (models.Player, bool, error)
	FindMany(ctx context.Context, steamIDs []string) (map[string]models.Player, error)
	Create(ctx context.Context, player models.Player) error
	Touch(ctx context.Context, steamID string, at time.Time) error
	SaveLoadout(ctx context.Context, steamID string, loadout models.Loadout) error
	CommitInventory(ctx context.Context, steamID string, inventory []models.InventoryItem, wallet models.Wallet, price uint64) (bool, error)
	AppendPermanentItems(ctx context.Context, steamID string, items []models.InventoryItem) (models.Player, bool, error)
	SetName(ctx context.Context, steamID, name string) error
	FindByName(ctx context.Context, name string) (models.Player, bool, error)
	SaveSocial(ctx context.Context, steamID string, friends []models.Friend, requests []models.FriendRequest) error
	SetClanName(ctx context.Context, steamID, clanName string) error
	SaveAttachments(ctx context.Context, steamID string, attachments models.Attachments) error
	// SaveProgression writes everything a reward can change: exp, level,
	// currencies, inventory, records and progress.
	SaveProgression(ctx context.Context, player models.Player) error
	SetSilenced(ctx context.Context, steamID string, silenced bool) error
	// SetBan bans the account (nil lifts the ban).
	SetBan(ctx context.Context, steamID string, ban *models.Ban) error
	// Banned lists every banned account (id, name and ban only).
	Banned(ctx context.Context) ([]models.Player, error)
	// LiftExpiredBan lifts the account's ban only if it is a timed ban that
	// ended at or before now, and reports whether it did.
	LiftExpiredBan(ctx context.Context, steamID string, now time.Time) (bool, error)
	// RankByExp reports how many players have more exp than exp, and how many
	// players there are in total.
	RankByExp(ctx context.Context, exp uint64) (ahead int64, total int64, err error)
	// SetRankState stores the player's rank arrow state.
	SetRankState(ctx context.Context, steamID string, state models.RankState) error
}

type MongoPlayerRepository struct {
	collection *mongo.Collection
}

func NewMongoPlayerRepository(collection *mongo.Collection) *MongoPlayerRepository {
	return &MongoPlayerRepository{collection: collection}
}

// EnsureNameIndex makes names unique (ignoring case) in the database itself,
// so two renames at the same moment cannot both take a name. It fails while
// existing accounts already share a name; DuplicateNames lists them.
func (r *MongoPlayerRepository) EnsureNameIndex(ctx context.Context) error {
	_, err := r.collection.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "name", Value: 1}},
		Options: options.Index().SetName(nameIndexName).SetUnique(true).SetCollation(nameCollation),
	})
	return err
}

// DuplicateNames lists names (lower-cased) held by more than one account.
func (r *MongoPlayerRepository) DuplicateNames(ctx context.Context) ([]string, error) {
	cursor, err := r.collection.Aggregate(ctx, mongo.Pipeline{
		{{Key: "$group", Value: bson.M{"_id": bson.M{"$toLower": "$name"}, "n": bson.M{"$sum": 1}}}},
		{{Key: "$match", Value: bson.M{"n": bson.M{"$gt": 1}}}},
	})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var names []string
	for cursor.Next(ctx) {
		var row struct {
			Name string `bson:"_id"`
		}
		if err := cursor.Decode(&row); err != nil {
			return nil, err
		}
		names = append(names, row.Name)
	}
	return names, cursor.Err()
}

func (r *MongoPlayerRepository) Find(ctx context.Context, steamID string) (models.Player, bool, error) {
	var player models.Player
	err := r.collection.FindOne(ctx, bson.M{"_id": steamID}).Decode(&player)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return models.Player{}, false, nil
	}
	if err != nil {
		return models.Player{}, false, err
	}
	return player, true, nil
}

func (r *MongoPlayerRepository) FindMany(ctx context.Context, steamIDs []string) (map[string]models.Player, error) {
	found := make(map[string]models.Player, len(steamIDs))
	if len(steamIDs) == 0 {
		return found, nil
	}
	cursor, err := r.collection.Find(ctx, bson.M{"_id": bson.M{"$in": steamIDs}})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var players []models.Player
	if err := cursor.All(ctx, &players); err != nil {
		return nil, err
	}
	for _, player := range players {
		found[player.SteamID] = player
	}
	return found, nil
}

func (r *MongoPlayerRepository) Create(ctx context.Context, player models.Player) error {
	if _, err := r.collection.InsertOne(ctx, player); err != nil {
		if isNameConflict(err) {
			return ErrNameTaken
		}
		if mongo.IsDuplicateKeyError(err) {
			return ErrAlreadyExists
		}
		return err
	}
	return nil
}

func (r *MongoPlayerRepository) Touch(ctx context.Context, steamID string, at time.Time) error {
	_, err := r.collection.UpdateByID(ctx, steamID, bson.M{"$set": bson.M{"last_login": at}})
	return err
}

func (r *MongoPlayerRepository) SaveLoadout(ctx context.Context, steamID string, loadout models.Loadout) error {
	_, err := r.collection.UpdateByID(ctx, steamID, bson.M{"$set": bson.M{"loadout": loadout}})
	return err
}

func (r *MongoPlayerRepository) CommitInventory(ctx context.Context, steamID string, inventory []models.InventoryItem, wallet models.Wallet, price uint64) (bool, error) {
	filter := bson.M{"_id": steamID}
	update := bson.M{"$set": bson.M{"inventory": inventory}}
	if price > 0 {
		field := walletField(wallet)
		filter[field] = bson.M{"$gte": price}
		update["$inc"] = bson.M{field: -int64(price)}
	}
	res, err := r.collection.UpdateOne(ctx, filter, update)
	if err != nil {
		return false, err
	}
	return res.MatchedCount > 0, nil
}

func (r *MongoPlayerRepository) AppendPermanentItems(ctx context.Context, steamID string, items []models.InventoryItem) (models.Player, bool, error) {
	serials := make([]uint16, 0, len(items))
	indexes := make([]uint32, 0, len(items))
	for _, item := range items {
		serials = append(serials, item.Serial)
		indexes = append(indexes, item.ItemIndex)
	}
	// Append in one update and retry if another grant used an item or serial
	// selected by this batch. A missing legacy inventory starts as an array.
	filter := bson.M{
		"_id":              steamID,
		"inventory.serial": bson.M{"$nin": serials},
		"inventory": bson.M{"$not": bson.M{"$elemMatch": bson.M{
			"item_index": bson.M{"$in": indexes},
			"expires_at": bson.M{"$in": bson.A{nil, time.Time{}}},
		}}},
	}
	update := mongo.Pipeline{{{Key: "$set", Value: bson.M{
		"inventory": bson.M{"$concatArrays": bson.A{
			bson.M{"$ifNull": bson.A{"$inventory", bson.A{}}}, bson.M{"$literal": items},
		}},
	}}}}
	var player models.Player
	err := r.collection.FindOneAndUpdate(ctx, filter, update, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&player)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return models.Player{}, false, nil
	}
	return player, err == nil, err
}

func (r *MongoPlayerRepository) SaveAttachments(ctx context.Context, steamID string, attachments models.Attachments) error {
	_, err := r.collection.UpdateByID(ctx, steamID, bson.M{"$set": bson.M{"attachments": attachments}})
	return err
}

func (r *MongoPlayerRepository) FindByName(ctx context.Context, name string) (models.Player, bool, error) {
	var player models.Player
	err := r.collection.FindOne(ctx, bson.M{"name": name}, options.FindOne().SetCollation(nameCollation)).Decode(&player)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return models.Player{}, false, nil
	}
	if err != nil {
		return models.Player{}, false, err
	}
	return player, true, nil
}

func (r *MongoPlayerRepository) SaveSocial(ctx context.Context, steamID string, friends []models.Friend, requests []models.FriendRequest) error {
	_, err := r.collection.UpdateByID(ctx, steamID, bson.M{"$set": bson.M{
		"friends":         friends,
		"friend_requests": requests,
	}})
	return err
}

func (r *MongoPlayerRepository) SetName(ctx context.Context, steamID, name string) error {
	_, err := r.collection.UpdateByID(ctx, steamID, bson.M{"$set": bson.M{"name": name}})
	if isNameConflict(err) {
		return ErrNameTaken
	}
	return err
}

func (r *MongoPlayerRepository) SetClanName(ctx context.Context, steamID, clanName string) error {
	update := bson.M{"$set": bson.M{"clan_name": clanName}}
	if clanName == "" {
		update = bson.M{"$unset": bson.M{"clan_name": ""}}
	}
	_, err := r.collection.UpdateByID(ctx, steamID, update)
	return err
}

func walletField(w models.Wallet) string {
	if w == models.WalletCash {
		return "cash"
	}
	return "point"
}

func (r *MongoPlayerRepository) SaveProgression(ctx context.Context, player models.Player) error {
	_, err := r.collection.UpdateByID(ctx, player.SteamID, bson.M{"$set": bson.M{
		"exp":       player.Exp,
		"level":     player.Level,
		"point":     player.Point,
		"cash":      player.Cash,
		"inventory": player.Inventory,
		"records":   player.Records,
		"progress":  player.Progress,
	}})
	return err
}

func (r *MongoPlayerRepository) SetSilenced(ctx context.Context, steamID string, silenced bool) error {
	_, err := r.collection.UpdateByID(ctx, steamID, bson.M{"$set": bson.M{"silenced": silenced}})
	return err
}

func (r *MongoPlayerRepository) RankByExp(ctx context.Context, exp uint64) (int64, int64, error) {
	ahead, err := r.collection.CountDocuments(ctx, bson.M{"exp": bson.M{"$gt": exp}})
	if err != nil {
		return 0, 0, err
	}
	total, err := r.collection.CountDocuments(ctx, bson.M{})
	return ahead, total, err
}

func (r *MongoPlayerRepository) Banned(ctx context.Context) ([]models.Player, error) {
	cursor, err := r.collection.Find(ctx, bson.M{"banned": true},
		options.Find().SetProjection(bson.M{"_id": 1, "name": 1, "banned": 1, "ban": 1}))
	if err != nil {
		return nil, err
	}
	var players []models.Player
	if err := cursor.All(ctx, &players); err != nil {
		return nil, err
	}
	return players, nil
}

func (r *MongoPlayerRepository) LiftExpiredBan(ctx context.Context, steamID string, now time.Time) (bool, error) {
	result, err := r.collection.UpdateOne(ctx,
		bson.M{"_id": steamID, "banned": true, "ban.until": bson.M{"$exists": true, "$lte": now}},
		bson.M{"$set": bson.M{"banned": false}, "$unset": bson.M{"ban": ""}})
	if err != nil {
		return false, err
	}
	return result.ModifiedCount > 0, nil
}

func (r *MongoPlayerRepository) SetBan(ctx context.Context, steamID string, ban *models.Ban) error {
	update := bson.M{"$set": bson.M{"banned": true, "ban": ban}}
	if ban == nil {
		update = bson.M{"$set": bson.M{"banned": false}, "$unset": bson.M{"ban": ""}}
	}
	_, err := r.collection.UpdateByID(ctx, steamID, update)
	return err
}

func (r *MongoPlayerRepository) SetRankState(ctx context.Context, steamID string, state models.RankState) error {
	_, err := r.collection.UpdateByID(ctx, steamID, bson.M{"$set": bson.M{"rank_state": state}})
	return err
}

// Package db stores groups, banned users and DJs. It is off without MONGO_URI.
package db

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type DB struct {
	db     *mongo.Database
	banned sync.Map // user ID -> true
	seen   sync.Map // group ID -> true
}

func timeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 3*time.Second)
}

func Open() *DB {
	d := &DB{}
	uri := strings.TrimSpace(os.Getenv("MONGO_URI"))
	if uri == "" {
		return d
	}
	c, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		slog.Error("mongo failed, check MONGO_URI") // err may contain the password
		return d
	}
	d.db = c.Database("musicbot")
	ctx, cancel := timeout()
	defer cancel()
	for _, id := range d.ids(ctx, "banned") {
		d.banned.Store(id, true)
	}
	return d
}

func (d *DB) On() bool { return d.db != nil }

func (d *DB) ids(ctx context.Context, coll string) (out []int64) {
	cur, err := d.db.Collection(coll).Find(ctx, bson.M{})
	if err != nil {
		slog.Warn("mongo read failed", "error", err)
		return nil
	}
	var rows []struct {
		ID int64 `bson:"_id"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		slog.Warn("mongo read failed", "error", err)
	}
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

// AddGroup saves a group and returns true if it is new.
func (d *DB) AddGroup(id int64) bool {
	if d.db == nil {
		return false
	}
	if _, ok := d.seen.LoadOrStore(id, true); ok {
		return false
	}
	ctx, cancel := timeout()
	defer cancel()
	r, err := d.db.Collection("groups").UpdateOne(ctx, bson.M{"_id": id},
		bson.M{"$set": bson.M{"_id": id}}, options.UpdateOne().SetUpsert(true))
	if err != nil {
		d.seen.Delete(id)
		slog.Warn("mongo save failed", "error", err)
		return false
	}
	return r.UpsertedCount > 0
}

func (d *DB) Groups() []int64 {
	if d.db == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return d.ids(ctx, "groups")
}

func (d *DB) Banned(id int64) bool { _, ok := d.banned.Load(id); return ok }

func (d *DB) SetBan(id int64, ban bool) error {
	if ban {
		d.banned.Store(id, true)
	} else {
		d.banned.Delete(id)
	}
	if d.db == nil {
		return nil
	}
	ctx, cancel := timeout()
	defer cancel()
	c := d.db.Collection("banned")
	if !ban {
		_, err := c.DeleteOne(ctx, bson.M{"_id": id})
		return err
	}
	_, err := c.UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"_id": id}}, options.UpdateOne().SetUpsert(true))
	return err
}

func djKey(chat, user int64) bson.M { return bson.M{"chat": chat, "user": user} }

func (d *DB) SetDJ(chat, user int64, on bool) error {
	ctx, cancel := timeout()
	defer cancel()
	c := d.db.Collection("djs")
	if !on {
		_, err := c.DeleteOne(ctx, djKey(chat, user))
		return err
	}
	_, err := c.UpdateOne(ctx, djKey(chat, user), bson.M{"$set": djKey(chat, user)}, options.UpdateOne().SetUpsert(true))
	return err
}

func (d *DB) IsDJ(chat, user int64) bool {
	if d.db == nil {
		return false
	}
	ctx, cancel := timeout()
	defer cancel()
	return d.db.Collection("djs").FindOne(ctx, djKey(chat, user)).Err() == nil
}

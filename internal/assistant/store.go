package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Saved songs: queries (words -> video page) and songs (video page -> Telegram file).
var queries, songs *mongo.Collection

type saved struct {
	Page  string `bson:"_id"`
	Title string `bson:"title"`
	File  string `bson:"file"`
}

// openStore turns saving on if MONGO_URI and CACHE_CHANNEL_ID are set.
func openStore() {
	uri := env("MONGO_URI")
	if uri == "" || env("CACHE_CHANNEL_ID") == "" {
		slog.Info("song saving is off")
		return
	}
	c, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		slog.Error("mongo failed, check MONGO_URI") // err may contain the password
		return
	}
	db := c.Database("musicbot")
	queries, songs = db.Collection("queries"), db.Collection("songs")
	slog.Info("song saving is on")
}

// fromStore returns a saved song, downloaded from Telegram.
func fromStore(query string) (Song, bool) {
	if songs == nil {
		return Song{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	find, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	var q struct {
		Page string `bson:"page"`
	}
	var s saved
	if queries.FindOne(find, bson.M{"_id": query}).Decode(&q) != nil ||
		songs.FindOne(find, bson.M{"_id": q.Page}).Decode(&s) != nil {
		return Song{}, false
	}
	path, err := fromTelegram(ctx, s.File)
	if err != nil {
		slog.Warn("saved song failed", "error", err)
		return Song{}, false
	}
	return Song{Title: s.Title, Page: s.Page, Path: path}, true
}

var (
	saving   sync.Map // pages being saved now
	saveSlot = make(chan struct{}, 1)
)

// remember links the words to the video and saves the audio in the background.
func remember(query string, s Song) {
	if songs == nil {
		return
	}
	// keep our own link to the file, playback deletes the original
	copyPath := ""
	if s.Path != "" {
		if os.Link(s.Path, s.Path+".save") == nil {
			copyPath = s.Path + ".save"
		}
	}
	s.Path = copyPath
	go func() {
		defer func() {
			if s.Path != "" {
				_ = os.Remove(s.Path)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		_, err := queries.UpdateOne(ctx, bson.M{"_id": query},
			bson.M{"$set": bson.M{"page": s.Page}}, options.UpdateOne().SetUpsert(true))
		if err != nil {
			slog.Warn("mongo save failed", "error", err)
			return
		}
		if songs.FindOne(ctx, bson.M{"_id": s.Page}).Err() == nil {
			return // already saved under other words
		}
		if _, busy := saving.LoadOrStore(s.Page, true); busy {
			return
		}
		defer saving.Delete(s.Page)
		saveSlot <- struct{}{} // one at a time, so playback keeps the CPU
		defer func() { <-saveSlot }()

		if s.Path == "" {
			if err := download(&s); err != nil {
				slog.Warn("save download failed", "error", err)
				return
			}
		}
		file, err := toTelegram(ctx, s)
		if err != nil {
			slog.Warn("save upload failed", "error", err)
			return
		}
		_, err = songs.UpdateOne(ctx, bson.M{"_id": s.Page},
			bson.M{"$set": bson.M{"title": s.Title, "file": file}}, options.UpdateOne().SetUpsert(true))
		if err != nil {
			slog.Warn("mongo save failed", "error", err)
		}
	}()
}

// safe removes the bot token from errors.
func safe(err error) error {
	return errors.New(strings.ReplaceAll(err.Error(), env("BOT_TOKEN"), "<token>"))
}

func call(req *http.Request, out any) error {
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return safe(err)
	}
	defer res.Body.Close()
	var r struct {
		OK          bool
		Description string
		Result      json.RawMessage
	}
	if err := json.NewDecoder(res.Body).Decode(&r); err != nil {
		return err
	}
	if !r.OK {
		return errors.New(r.Description)
	}
	return json.Unmarshal(r.Result, out)
}

func toTelegram(ctx context.Context, s Song) (string, error) {
	data, err := os.ReadFile(s.Path)
	if err != nil {
		return "", err
	}
	if len(data) > 20<<20 {
		return "", errors.New("file over 20 MB, bots cannot download it later")
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	w.WriteField("chat_id", env("CACHE_CHANNEL_ID"))
	w.WriteField("caption", s.Title)
	w.WriteField("disable_content_type_detection", "true")
	f, err := w.CreateFormFile("document", filepath.Base(s.Path))
	if err != nil {
		return "", err
	}
	f.Write(data)
	w.Close()
	req, err := http.NewRequestWithContext(ctx, "POST", "https://api.telegram.org/bot"+env("BOT_TOKEN")+"/sendDocument", &body)
	if err != nil {
		return "", safe(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	var msg struct {
		Document struct {
			FileID string `json:"file_id"`
		}
	}
	if err := call(req, &msg); err != nil {
		return "", err
	}
	if msg.Document.FileID == "" {
		return "", errors.New("no file id")
	}
	return msg.Document.FileID, nil
}

func fromTelegram(ctx context.Context, id string) (string, error) {
	base := "https://api.telegram.org/"
	req, err := http.NewRequestWithContext(ctx, "GET", base+"bot"+env("BOT_TOKEN")+"/getFile?file_id="+id, nil)
	if err != nil {
		return "", safe(err)
	}
	var file struct {
		Path string `json:"file_path"`
	}
	if err := call(req, &file); err != nil {
		return "", err
	}
	req, err = http.NewRequestWithContext(ctx, "GET", base+"file/bot"+env("BOT_TOKEN")+"/"+file.Path, nil)
	if err != nil {
		return "", safe(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", safe(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("file download: %d", res.StatusCode)
	}
	out, err := os.CreateTemp("", "saved-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, res.Body)
	out.Close()
	if err != nil {
		os.Remove(out.Name())
		return "", safe(err)
	}
	return out.Name(), nil
}

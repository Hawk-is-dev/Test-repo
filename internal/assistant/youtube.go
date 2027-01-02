package assistant

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/annihilatorrrr/gotgcall"
)

// Song plays from URL (fast) or from Path (downloaded fallback).
type Song struct{ Title, Page, URL, Path string }

func (s *Song) source() gotgcall.Source {
	if s.Path != "" {
		return gotgcall.FromFile(s.Path, gotgcall.EncodeOptions{})
	}
	return gotgcall.FromURL(s.URL, gotgcall.EncodeOptions{})
}

var slots = make(chan struct{}, 3) // max 3 yt-dlp at once

type cached struct {
	song Song
	at   time.Time
}

var cache sync.Map // query -> cached

func target(query string) (string, error) {
	if !strings.HasPrefix(query, "http") {
		return "ytsearch1:" + query, nil
	}
	// public bot: only YouTube links
	u, err := url.Parse(query)
	if err != nil {
		return "", errors.New("invalid link")
	}
	switch u.Hostname() {
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com", "youtu.be":
		return query, nil
	}
	return "", errors.New("only YouTube links are supported")
}

func ytdlp(to string, extra ...string) ([]string, error) {
	slots <- struct{}{}
	defer func() { <-slots }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	args := []string{"--no-playlist", "--no-warnings", "--js-runtimes", "node",
		"-f", "bestaudio[protocol^=http]/bestaudio/best",
		"--match-filter", "!is_live & duration < 900",
		"--extractor-args", "youtube:skip=hls,dash,translated_subs"}
	args = append(args, extra...)
	if c := os.Getenv("YT_COOKIES"); c != "" {
		f, err := os.CreateTemp("", "cookies-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(f.Name())
		_, err = f.WriteString(c + "\n")
		f.Close()
		if err != nil {
			return nil, err
		}
		args = append(args, "--cookies", f.Name())
	}
	var out, errOut strings.Builder
	cmd := exec.CommandContext(ctx, "yt-dlp", append(args, "--", to)...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		lines := strings.Split(strings.TrimSpace(errOut.String()), "\n")
		return nil, fmt.Errorf("yt-dlp: %.300s", lines[len(lines)-1])
	}
	return strings.Split(strings.TrimSpace(out.String()), "\n"), nil
}

// resolve finds the song and its direct audio link without downloading.
func resolve(query string) (Song, error) {
	key := query
	if !strings.HasPrefix(key, "http") {
		key = strings.ToLower(key)
	}
	if v, ok := cache.Load(key); ok && time.Since(v.(cached).at) < time.Hour {
		return v.(cached).song, nil
	}
	start := time.Now()
	if s, ok := fromStore(key); ok {
		slog.Info("timing", "step", "saved song", "ms", time.Since(start).Milliseconds())
		return s, nil
	}
	to, err := target(query)
	if err != nil {
		return Song{}, err
	}
	start = time.Now()
	s, down, err := askWorker(to)
	if down {
		slog.Warn("worker unreachable, using yt-dlp directly", "error", err)
		s, err = resolveCLI(to)
	}
	slog.Info("timing", "step", "yt-dlp", "worker", !down, "ms", time.Since(start).Milliseconds())
	if err != nil {
		return Song{}, err
	}
	// drop expired entries so the cache does not grow forever
	cache.Range(func(k, v any) bool {
		if time.Since(v.(cached).at) >= time.Hour {
			cache.Delete(k)
		}
		return true
	})
	// downloaded files are deleted after playing, so only links are cached
	if s.Path == "" {
		cache.Store(key, cached{s, time.Now()})
	}
	remember(key, s)
	return s, nil
}

func resolveCLI(to string) (Song, error) {
	res, err := ytdlp(to, "--print", "%(title)s", "--print", "%(webpage_url)s", "--print", "urls")
	if err != nil {
		return Song{}, err
	}
	if len(res) < 3 {
		return Song{}, errors.New("song not found, or it is live / longer than 15 minutes")
	}
	return Song{Title: res[0], Page: res[1], URL: res[2]}, nil
}

// download is the fallback when direct streaming fails.
func download(s *Song) error {
	base := fmt.Sprintf("/tmp/song-%d", time.Now().UnixNano())
	res, err := ytdlp(s.Page, "--max-filesize", "50M", "-o", base+".%(ext)s", "--print", "after_move:filepath")
	if err != nil {
		return err
	}
	if res[0] == "" {
		return errors.New("download failed")
	}
	s.Path = res[0]
	return nil
}

package assistant

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

type Song struct{ Title, Path string }

var slots = make(chan struct{}, 3) // ek saath 3 download

func download(query string) (Song, error) {
	target := "ytsearch1:" + query
	if strings.HasPrefix(query, "http") {
		// public bot: sirf YouTube links allow
		u, err := url.Parse(query)
		if err != nil {
			return Song{}, errors.New("link galat hai")
		}
		switch u.Hostname() {
		case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com", "youtu.be":
			target = query
		default:
			return Song{}, errors.New("sirf YouTube link chalega")
		}
	}
	slots <- struct{}{}
	defer func() { <-slots }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	base := fmt.Sprintf("/tmp/song-%d", time.Now().UnixNano())
	args := []string{"--no-playlist", "--no-warnings", "--js-runtimes", "node",
		"-f", "bestaudio/best", "--max-filesize", "50M",
		"--match-filter", "!is_live & duration < 900",
		"-o", base + ".%(ext)s",
		"--print", "after_move:%(title)s", "--print", "after_move:filepath"}
	if c := os.Getenv("YT_COOKIES"); c != "" {
		file := base + ".cookies"
		if err := os.WriteFile(file, []byte(c+"\n"), 0o600); err != nil {
			return Song{}, err
		}
		defer os.Remove(file)
		args = append(args, "--cookies", file)
	}
	var out, errOut strings.Builder
	cmd := exec.CommandContext(ctx, "yt-dlp", append(args, "--", target)...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		lines := strings.Split(strings.TrimSpace(errOut.String()), "\n")
		return Song{}, fmt.Errorf("yt-dlp: %.300s", lines[len(lines)-1])
	}
	res := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(res) < 2 {
		return Song{}, errors.New("gaana nahi mila, ya live / 15 minute se lamba hai")
	}
	return Song{Title: res[0], Path: res[1]}, nil
}

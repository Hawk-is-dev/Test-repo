package assistant

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"time"
)

// runWorker keeps the yt-dlp worker alive.
func runWorker() {
	for {
		cmd := exec.Command("python3", "/worker.py")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		err := cmd.Run()
		slog.Warn("yt-dlp worker stopped, restarting", "error", err)
		time.Sleep(3 * time.Second)
	}
}

var workerClient = &http.Client{Timeout: time.Minute}

// askWorker returns down=true if the worker could not be reached.
func askWorker(to string) (s Song, down bool, err error) {
	body, _ := json.Marshal(map[string]string{"target": to})
	res, err := workerClient.Post("http://127.0.0.1:8765", "application/json", bytes.NewReader(body))
	if err != nil {
		return s, true, err
	}
	defer res.Body.Close()
	var r struct{ Title, Page, Path, Error string }
	if err := json.NewDecoder(res.Body).Decode(&r); err != nil {
		return s, true, err
	}
	if r.Error != "" {
		return s, false, errors.New(r.Error)
	}
	return Song{Title: r.Title, Page: r.Page, Path: r.Path}, false, nil
}

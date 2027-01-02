package assistant

import (
	"log/slog"
	"net/url"
	"slices"
	"sync"
	"time"
)

// Force plays queue item pos right away.
func (a *Assistant) Force(chat int64, pos int) {
	id := channelID(chat)
	r := a.room(id)
	r.mu.Lock()
	if pos < 1 || pos > len(r.queue) {
		r.mu.Unlock()
		return
	}
	song := r.queue[pos-1]
	r.queue = slices.Delete(r.queue, pos-1, pos)
	r.queue = slices.Insert(r.queue, 0, song)
	r.mu.Unlock()
	a.next(id)
}

// SkipN drops n-1 queued songs and then skips.
func (a *Assistant) SkipN(chat int64, n int) {
	for ; n > 1; n-- {
		if a.Remove(chat, 1) != nil {
			break
		}
	}
	a.Skip(chat)
}

var sleepers sync.Map // chat ID -> *time.Timer

// Sleep stops the music after d. d = 0 cancels.
func (a *Assistant) Sleep(chat int64, d time.Duration) {
	if t, ok := sleepers.LoadAndDelete(chat); ok {
		t.(*time.Timer).Stop()
	}
	if d > 0 {
		sleepers.Store(chat, time.AfterFunc(d, func() { a.Stop(chat) }))
	}
}

// ToggleAutoplay switches autoplay and returns the new state.
func (a *Assistant) ToggleAutoplay(chat int64) (on bool, err error) {
	err = a.with(chat, func(_ int64, r *room) error {
		r.auto = !r.auto
		on = r.auto
		return nil
	})
	return on, err
}

func videoID(page string) string {
	u, err := url.Parse(page)
	if err != nil {
		return ""
	}
	return u.Query().Get("v")
}

// autoplay picks a similar song from the YouTube mix of the last one.
func (a *Assistant) autoplay(id int64, page string, gen int, recent []string) {
	v := videoID(page)
	if v == "" {
		return
	}
	list, err := ytdlp("https://www.youtube.com/watch?v="+v+"&list=RD"+v,
		"--yes-playlist", "--flat-playlist", "--playlist-items", "2:12", "--print", "url")
	if err != nil {
		slog.Warn("autoplay failed", "error", err)
		return
	}
	for _, link := range list {
		if link == "" || slices.Contains(recent, videoID(link)) {
			continue
		}
		song, err := resolve(link)
		if err != nil {
			continue
		}
		r := a.room(id)
		r.mu.Lock()
		defer r.mu.Unlock()
		// do nothing if someone stopped or played a song meanwhile
		if r.gen != gen || r.cur != nil || !r.auto {
			return
		}
		if err := a.start(id, r, &song); err != nil {
			slog.Warn("autoplay failed", "error", err)
			return
		}
		r.cur = &song
		return
	}
}

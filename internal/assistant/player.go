package assistant

import (
	"errors"
	"log/slog"
	"os"
	"slices"
	"sync"
	"time"
)

type room struct {
	mu    sync.Mutex
	cur   *Song
	queue []Song
	leave func()
	loop  int
	auto   bool
	gen    int      // grows on every stop
	recent []string // last played video IDs, for autoplay
	timer *time.Timer // leaves the VC after being idle
}

// wait keeps the assistant in the VC for a while, so the next /play
// does not have to join again. r.mu must be locked.
func (a *Assistant) wait(id int64, r *room) {
	_, _ = a.calls.Pause(id)
	if r.cur != nil {
		_ = os.Remove(r.cur.Path)
	}
	r.cur, r.loop = nil, 0
	if r.timer != nil {
		r.timer.Stop()
	}
	r.timer = time.AfterFunc(3*time.Minute, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.cur == nil {
			a.close(id, r)
		}
	})
}

func (a *Assistant) room(id int64) *room {
	r, _ := a.rooms.LoadOrStore(id, &room{})
	return r.(*room)
}

// channelID Bot API ki chat ID (-100...) ko channel ID banata hai.
func channelID(chat int64) int64 { return -chat - 1000000000000 }

// Play starts or queues a song. pos 0 means it started now.
func (a *Assistant) Play(chat int64, query string) (Song, int, error) {
	id := channelID(chat)
	// the assistant also receives the /play message, so it learns the group
	ch, ok := a.chans.Load(id)
	for i := 0; !ok && i < 30; i++ {
		time.Sleep(100 * time.Millisecond)
		ch, ok = a.chans.Load(id)
	}
	if !ok {
		return Song{}, 0, errors.New("add the assistant to this group, then send /play again")
	}
	// search while joining the voice chat
	var song Song
	var findErr error
	found := make(chan struct{})
	go func() {
		defer close(found)
		song, findErr = resolve(query)
	}()
	r := a.room(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cur == nil {
		if _, err := a.calls.GetState(id); err != nil {
			t := time.Now()
			leave, err := a.join(ch)
			slog.Info("timing", "step", "vc join", "ms", time.Since(t).Milliseconds())
			if err != nil {
				return Song{}, 0, err
			}
			r.leave = leave
		}
	}
	// unlock while searching, so /stop works right away
	gen := r.gen
	r.mu.Unlock()
	<-found
	r.mu.Lock()
	if r.gen != gen {
		if findErr == nil && song.Path != "" {
			_ = os.Remove(song.Path)
		}
		return Song{}, 0, errors.New("cancelled by /stop")
	}
	if findErr != nil {
		if r.cur == nil {
			a.close(id, r)
		}
		return Song{}, 0, findErr
	}
	if r.cur != nil {
		if len(r.queue) >= 20 {
			_ = os.Remove(song.Path)
			return song, 0, errors.New("the queue is full")
		}
		r.queue = append(r.queue, song)
		return song, len(r.queue), nil
	}
	if err := a.start(id, r, &song); err != nil {
		a.close(id, r)
		return song, 0, err
	}
	r.cur = &song
	return song, 0, nil
}

// start streams a song, downloading it if the direct link fails. r.mu must be locked.
func (a *Assistant) start(id int64, r *room, s *Song) error {
	if _, err := a.calls.GetState(id); err != nil {
		ch, ok := a.chans.Load(id)
		if !ok {
			return errors.New("group not found")
		}
		leave, err := a.join(ch)
		if err != nil {
			return err
		}
		r.leave = leave
	}
	t := time.Now()
	err := a.calls.SetStreamSources(id, s.source())
	if err == nil {
		if r.timer != nil {
			r.timer.Stop()
		}
		_, _ = a.calls.Resume(id) // it was paused while idle
	}
	slog.Info("timing", "step", "stream start", "ms", time.Since(t).Milliseconds())
	if err == nil || s.Path != "" {
		return err
	}
	slog.Warn("direct stream failed, downloading", "error", err)
	if err := download(s); err != nil {
		return err
	}
	return a.start(id, r, s)
}

// close VC chhodta hai aur files saaf karta hai. r.mu locked hona chahiye.
func (a *Assistant) close(id int64, r *room) {
	if r.cur != nil {
		_ = os.Remove(r.cur.Path)
	}
	for _, s := range r.queue {
		_ = os.Remove(s.Path)
	}
	r.cur, r.queue, r.loop = nil, nil, 0
	r.auto = false
	r.gen++
	if r.leave != nil {
		r.leave()
		r.leave = nil
	}
}

func (a *Assistant) Stop(chat int64) {
	id := channelID(chat)
	r := a.room(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	a.close(id, r)
}

// Skip agla gaana chalata hai, queue khaali ho to VC chhodta hai.
func (a *Assistant) Skip(chat int64) { a.next(channelID(chat)) }

func (a *Assistant) next(id int64) {
	r := a.room(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cur == nil {
		return
	}
	for len(r.queue) > 0 {
		song := r.queue[0]
		r.queue = r.queue[1:]
		err := a.start(id, r, &song)
		if err == nil {
			_ = os.Remove(r.cur.Path)
			r.cur, r.loop = &song, 0
			return
		}
		slog.Error("next song failed", "error", err)
		_ = os.Remove(song.Path)
	}
	last := r.cur.Page
	r.recent = append(r.recent, videoID(last))
	if len(r.recent) > 30 {
		r.recent = r.recent[1:]
	}
	a.wait(id, r)
	if r.auto {
		go a.autoplay(id, last, r.gen, slices.Clone(r.recent))
	}
}

// ended is called when a song stops by itself.
func (a *Assistant) ended(id int64, streamErr error) {
	r := a.room(id)
	r.mu.Lock()
	if r.cur != nil {
		// direct link broke: download and play it again
		if streamErr != nil && r.cur.Path == "" {
			if download(r.cur) == nil && a.start(id, r, r.cur) == nil {
				r.mu.Unlock()
				return
			}
		} else if streamErr == nil && r.loop > 0 {
			r.loop--
			if a.start(id, r, r.cur) == nil {
				r.mu.Unlock()
				return
			}
		}
	}
	r.mu.Unlock()
	a.next(id)
}

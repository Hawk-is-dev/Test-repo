package assistant

import (
	"errors"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/annihilatorrrr/gotgcall"
)

type room struct {
	mu    sync.Mutex
	cur   *Song
	queue []Song
	leave func()
	loop  int
}

func (a *Assistant) room(id int64) *room {
	r, _ := a.rooms.LoadOrStore(id, &room{})
	return r.(*room)
}

// channelID Bot API ki chat ID (-100...) ko channel ID banata hai.
func channelID(chat int64) int64 { return -chat - 1000000000000 }

// Play gaana bajata hai. pos 0 matlab abhi chalu hua, warna queue mein number.
func (a *Assistant) Play(chat int64, query string) (Song, int, error) {
	id := channelID(chat)
	// assistant ko bhi /play message milta hai, usse group pata chalta hai
	ch, ok := a.chans.Load(id)
	for i := 0; !ok && i < 30; i++ {
		time.Sleep(100 * time.Millisecond)
		ch, ok = a.chans.Load(id)
	}
	if !ok {
		return Song{}, 0, errors.New("add the assistant to this group, then send /play again")
	}
	song, err := download(query)
	if err != nil {
		return song, 0, err
	}
	r := a.room(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cur != nil {
		if len(r.queue) >= 20 {
			_ = os.Remove(song.Path)
			return song, 0, errors.New("the queue is full")
		}
		r.queue = append(r.queue, song)
		return song, len(r.queue), nil
	}
	if _, err := a.calls.GetState(id); err != nil {
		leave, err := a.join(ch)
		if err != nil {
			_ = os.Remove(song.Path)
			return song, 0, err
		}
		r.leave = leave
	}
	if err := a.calls.SetStreamSources(id, gotgcall.FromFile(song.Path, gotgcall.EncodeOptions{})); err != nil {
		a.close(id, r)
		_ = os.Remove(song.Path)
		return song, 0, err
	}
	r.cur = &song
	return song, 0, nil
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
		err := a.calls.SetStreamSources(id, gotgcall.FromFile(song.Path, gotgcall.EncodeOptions{}))
		if err == nil {
			_ = os.Remove(r.cur.Path)
			r.cur, r.loop = &song, 0
			return
		}
		slog.Error("next song failed", "error", err)
		_ = os.Remove(song.Path)
	}
	a.close(id, r)
}

// ended is called when a song finishes by itself.
func (a *Assistant) ended(id int64) {
	r := a.room(id)
	r.mu.Lock()
	if r.cur != nil && r.loop > 0 {
		r.loop--
		if a.calls.SetStreamSources(id, gotgcall.FromFile(r.cur.Path, gotgcall.EncodeOptions{})) == nil {
			r.mu.Unlock()
			return
		}
	}
	r.mu.Unlock()
	a.next(id)
}

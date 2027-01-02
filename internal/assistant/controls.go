package assistant

import (
	"errors"
	"math/rand/v2"
	"os"
)

var errNothing = errors.New("nothing is playing")

// with runs fn while the room is locked and a song is playing.
func (a *Assistant) with(chat int64, fn func(id int64, r *room) error) error {
	id := channelID(chat)
	r := a.room(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cur == nil {
		return errNothing
	}
	return fn(id, r)
}

func (a *Assistant) Pause(chat int64) error {
	return a.with(chat, func(id int64, _ *room) error {
		ok, err := a.calls.Pause(id)
		if err == nil && !ok {
			err = errors.New("already paused")
		}
		return err
	})
}

func (a *Assistant) Resume(chat int64) error {
	return a.with(chat, func(id int64, _ *room) error {
		ok, err := a.calls.Resume(id)
		if err == nil && !ok {
			err = errors.New("not paused")
		}
		return err
	})
}

// Seek moves by ms; negative goes back.
func (a *Assistant) Seek(chat, ms int64) error {
	return a.with(chat, func(id int64, _ *room) error {
		if ms < 0 {
			// do not go before 0, that would end the song
			pos, err := a.calls.Time(id)
			if err != nil {
				return err
			}
			ms = max(ms, -int64(pos))
		}
		return a.calls.SeekBy(id, ms)
	})
}

// Loop repeats the current song n more times.
func (a *Assistant) Loop(chat int64, n int) error {
	return a.with(chat, func(_ int64, r *room) error {
		r.loop = n
		return nil
	})
}

func (a *Assistant) Shuffle(chat int64) error {
	return a.with(chat, func(_ int64, r *room) error {
		rand.Shuffle(len(r.queue), func(i, j int) { r.queue[i], r.queue[j] = r.queue[j], r.queue[i] })
		return nil
	})
}

// Remove deletes queue item n (starting at 1).
func (a *Assistant) Remove(chat int64, n int) error {
	return a.with(chat, func(_ int64, r *room) error {
		if n < 1 || n > len(r.queue) {
			return errors.New("no song at that position")
		}
		_ = os.Remove(r.queue[n-1].Path)
		r.queue = append(r.queue[:n-1], r.queue[n:]...)
		return nil
	})
}

// Queue returns the titles; the first one is playing now.
func (a *Assistant) Queue(chat int64) (titles []string, err error) {
	err = a.with(chat, func(_ int64, r *room) error {
		titles = append(titles, r.cur.Title)
		for _, s := range r.queue {
			titles = append(titles, s.Title)
		}
		return nil
	})
	return titles, err
}

// ActiveCalls counts the chats that are playing now.
func (a *Assistant) ActiveCalls() (n int) {
	a.rooms.Range(func(_, v any) bool {
		r := v.(*room)
		// a busy room is counted without waiting for it
		if !r.mu.TryLock() {
			n++
			return true
		}
		if r.cur != nil {
			n++
		}
		r.mu.Unlock()
		return true
	})
	return n
}

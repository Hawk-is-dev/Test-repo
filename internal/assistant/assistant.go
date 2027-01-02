// Package assistant user account se VC join karke audio bajata hai.
package assistant

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/amarnathcjd/gogram/telegram"
	"github.com/annihilatorrrr/gotgcall"
)

type Assistant struct {
	tg    *telegram.Client
	calls *gotgcall.Client
	chans sync.Map // channel ID -> *telegram.Channel
	rooms sync.Map // channel ID -> *room
}

// Start assistant ko chalu karta hai.
func Start() (*Assistant, error) {
	apiID, err := strconv.Atoi(env("API_ID"))
	if err != nil || env("API_HASH") == "" || env("SESSION_STRING") == "" {
		return nil, errors.New("API_ID, API_HASH, SESSION_STRING must be set")
	}
	tg, err := telegram.NewClient(telegram.ClientConfig{
		AppID: int32(apiID), AppHash: env("API_HASH"), StringSession: env("SESSION_STRING"),
	})
	if err != nil {
		return nil, fmt.Errorf("client: %w", err)
	}
	if err := tg.Connect(); err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	me, err := tg.GetMe()
	if err != nil {
		return nil, fmt.Errorf("session string is not working: %w", err)
	}
	calls, err := gotgcall.New(
		gotgcall.WithLogger(slog.Default()),
		gotgcall.WithNetworkTypes(gotgcall.NetworkTypeUDP4, gotgcall.NetworkTypeUDP6, gotgcall.NetworkTypeTCP4),
	)
	if err != nil {
		return nil, fmt.Errorf("gotgcall: %w", err)
	}
	a := &Assistant{tg: tg, calls: calls}
	calls.OnStreamEnd(func(id int64, _ gotgcall.StreamType, _ gotgcall.Device, err error) {
		if errors.Is(err, io.EOF) {
			err = nil
		}
		if err != nil {
			slog.Error("stream", "error", err)
		}
		go a.ended(id, err)
	})
	tg.On("message", a.onMessage)
	go runWorker()
	openStore()
	slog.Info("assistant chalu", "id", me.ID)
	return a, nil
}

func env(k string) string { return strings.TrimSpace(os.Getenv(k)) }

func (a *Assistant) Close() { _ = a.calls.Close() }

func (a *Assistant) onMessage(m *telegram.NewMessage) error {
	if m.Channel != nil {
		a.chans.Store(m.Channel.ID, m.Channel)
	}
	return nil
}

func (a *Assistant) joinOnce(v any) (func(), error) {
	ch := v.(*telegram.Channel)
	full, err := a.tg.ChannelsGetFullChannel(&telegram.InputChannelObj{ChannelID: ch.ID, AccessHash: ch.AccessHash})
	if err != nil {
		return nil, err
	}
	info, ok := full.FullChat.(*telegram.ChannelFull)
	if !ok || info.Call == nil {
		return nil, errors.New("start the voice chat first")
	}
	params, err := a.calls.CreateCall(ch.ID)
	if err != nil {
		return nil, err
	}
	// beech mein fail ho to call saaf karo
	done := false
	defer func() {
		if !done {
			_ = a.calls.Stop(ch.ID)
		}
	}()
	res, err := a.tg.PhoneJoinGroupCall(&telegram.PhoneJoinGroupCallParams{
		VideoStopped: true,
		Call:         info.Call,
		JoinAs:       &telegram.InputPeerSelf{},
		Params:       &telegram.DataJson{Data: params},
	})
	if err != nil {
		return nil, fmt.Errorf("join: %w", err)
	}
	remote := ""
	if u, ok := res.(*telegram.UpdatesObj); ok {
		for _, up := range u.Updates {
			if c, ok := up.(*telegram.UpdateGroupCallConnection); ok {
				remote = c.Params.Data
			}
		}
	}
	if remote == "" {
		return nil, errors.New("no connection data from Telegram")
	}
	if err := a.calls.Connect(ch.ID, remote); err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	done = true
	return func() {
		ssrc, err := a.calls.AudioSSRC(ch.ID)
		_ = a.calls.Stop(ch.ID)
		if err == nil {
			if _, err := a.tg.PhoneLeaveGroupCall(info.Call, int32(ssrc)); err != nil {
				slog.Warn("VC leave fail", "error", err)
			}
		}
	}, nil
}

// join joins the voice chat and returns a leave function. Telegram or
// WebRTC can fail for a moment, so it tries up to 3 times.
func (a *Assistant) join(v any) (leave func(), err error) {
	for try := 1; try <= 3; try++ {
		leave, err = a.joinOnce(v)
		if err == nil || !(strings.Contains(err.Error(), "ICE") || strings.Contains(err.Error(), "Timeout")) {
			break
		}
		slog.Warn("VC connect failed", "try", try, "error", err)
		time.Sleep(300 * time.Millisecond)
	}
	return leave, err
}

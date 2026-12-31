// Package assistant user account se VC join karke audio bajata hai.
package assistant

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/amarnathcjd/gogram/telegram"
	"github.com/annihilatorrrr/gotgcall"
)

type Assistant struct {
	tg    *telegram.Client
	calls *gotgcall.Client
	owner int64
}

// Start assistant ko chalu karta hai.
func Start() (*Assistant, error) {
	apiID, err := strconv.Atoi(env("API_ID"))
	if err != nil || env("API_HASH") == "" || env("SESSION_STRING") == "" {
		return nil, errors.New("API_ID, API_HASH, SESSION_STRING set karo")
	}
	owner, err := strconv.ParseInt(env("OWNER_ID"), 10, 64)
	if err != nil {
		return nil, errors.New("OWNER_ID set karo")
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
		return nil, fmt.Errorf("session string kaam nahi kar rahi: %w", err)
	}
	calls, err := gotgcall.New(
		gotgcall.WithLogger(slog.Default()),
		gotgcall.WithNetworkTypes(gotgcall.NetworkTypeUDP4, gotgcall.NetworkTypeUDP6, gotgcall.NetworkTypeTCP4),
	)
	if err != nil {
		return nil, fmt.Errorf("gotgcall: %w", err)
	}
	a := &Assistant{tg: tg, calls: calls, owner: owner}
	tg.On("message", a.onMessage)
	slog.Info("assistant chalu", "id", me.ID)
	return a, nil
}

func env(k string) string { return strings.TrimSpace(os.Getenv(k)) }

func (a *Assistant) Close() { _ = a.calls.Close() }

func (a *Assistant) onMessage(m *telegram.NewMessage) error {
	if strings.TrimSpace(m.Text()) != ".vctest" || m.SenderID() != a.owner {
		return nil
	}
	if m.Channel == nil {
		_, err := m.Reply("Ye supergroup mein chalao.")
		return err
	}
	start := time.Now()
	if err := a.play(m.Channel); err != nil {
		slog.Error("vctest fail", "error", err)
		_, err = m.Reply("VC test fail: " + err.Error())
		return err
	}
	_, err := m.Reply(fmt.Sprintf("Audio chalu. Time: %d ms", time.Since(start).Milliseconds()))
	return err
}

func (a *Assistant) play(ch *telegram.Channel) error {
	full, err := a.tg.ChannelsGetFullChannel(&telegram.InputChannelObj{ChannelID: ch.ID, AccessHash: ch.AccessHash})
	if err != nil {
		return err
	}
	info, ok := full.FullChat.(*telegram.ChannelFull)
	if !ok || info.Call == nil {
		return errors.New("pehle voice chat chalu karo")
	}
	params, err := a.calls.CreateCall(ch.ID)
	if err != nil {
		return err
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
		return fmt.Errorf("join: %w", err)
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
		return errors.New("Telegram se connection data nahi mila")
	}
	if err := a.calls.Connect(ch.ID, remote); err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	if err := a.calls.SetStreamSources(ch.ID, gotgcall.FromFile("/test.mp3", gotgcall.EncodeOptions{})); err != nil {
		return fmt.Errorf("stream: %w", err)
	}
	done = true
	return nil
}

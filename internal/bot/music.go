package bot

import (
	"context"
	"html"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"music-bot/internal/telegram"
)

// isAdmin skip/stop ke liye group admin check karta hai.
func (b *Bot) isAdmin(ctx context.Context, m *telegram.Message) bool {
	if m.From.ID == 1087968824 { // anonymous admin
		return true
	}
	var r struct {
		Status string `json:"status"`
	}
	err := b.tg.Call(ctx, "getChatMember", map[string]any{"chat_id": m.Chat.ID, "user_id": m.From.ID}, &r)
	return err == nil && (r.Status == "creator" || r.Status == "administrator")
}

func (b *Bot) music(ctx context.Context, m *telegram.Message, cmd string) error {
	// download mein time lagta hai, isliye 30s wali limit hata di
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
	defer cancel()
	reply := func(text string) error {
		_, err := b.tg.SendRich(ctx, m, "<p>"+html.EscapeString(text)+"</p>", text)
		return err
	}
	if b.player == nil {
		return reply("Assistant band hai, logs check karo.")
	}
	if !strings.HasPrefix(strconv.FormatInt(m.Chat.ID, 10), "-100") {
		return reply("Ye command group mein chalao.")
	}
	if cmd != "play" {
		if !b.isAdmin(ctx, m) {
			return reply("Sirf admin ye kar sakta hai.")
		}
		if cmd == "skip" {
			b.player.Skip(m.Chat.ID)
			return reply("Skip ho gaya.")
		}
		b.player.Stop(m.Chat.ID)
		return reply("Band kar diya.")
	}
	_, query, _ := strings.Cut(strings.TrimSpace(m.Text), " ")
	query = strings.TrimSpace(query)
	if query == "" {
		return reply("Aise likho: /play gaane ka naam")
	}
	start := time.Now()
	id, err := b.tg.SendRich(ctx, m, "<p>🔎 Dhoondh raha hoon...</p>", "Dhoondh raha hoon...")
	if err != nil {
		return err
	}
	song, pos, err := b.player.Play(m.Chat.ID, query)
	var text string
	switch {
	case err != nil:
		slog.Error("play fail", "chat", m.Chat.ID, "error", err)
		text = "❌ " + err.Error()
	case pos > 0:
		text = "➕ Queue #" + strconv.Itoa(pos) + ": " + song.Title
	default:
		text = "▶️ " + song.Title + " (" + time.Since(start).Round(100*time.Millisecond).String() + ")"
	}
	return b.tg.EditRich(ctx, m.Chat.ID, id, "<p>"+html.EscapeString(text)+"</p>")
}

package bot

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"music-bot/internal/telegram"
)

var controls = map[string]any{"inline_keyboard": [][]map[string]string{{
	{"text": "⏸", "callback_data": "pause"},
	{"text": "▶️", "callback_data": "resume"},
	{"text": "⏭", "callback_data": "skip"},
	{"text": "⏹", "callback_data": "stop"},
}}}

// isAdmin checks if the user is a group admin.
func (b *Bot) isAdmin(ctx context.Context, chat, user int64) bool {
	if user == 1087968824 { // anonymous admin
		return true
	}
	var r struct {
		Status string `json:"status"`
	}
	err := b.tg.Call(ctx, "getChatMember", map[string]any{"chat_id": chat, "user_id": user}, &r)
	return err == nil && (r.Status == "creator" || r.Status == "administrator")
}

// control runs an admin command and returns the text to show.
func (b *Bot) control(chat int64, cmd, arg string) string {
	n, numErr := strconv.Atoi(arg)
	var err error
	var ok string
	switch cmd {
	case "pause":
		err, ok = b.player.Pause(chat), "⏸ Paused."
	case "resume":
		err, ok = b.player.Resume(chat), "▶️ Resumed."
	case "sleep":
		if arg == "off" {
			b.player.Sleep(chat, 0)
			return "⏰ Sleep timer off."
		}
		d, e := time.ParseDuration(arg)
		if e != nil || d < time.Minute || d > 12*time.Hour {
			return "Usage: /sleep 30m or /sleep off"
		}
		b.player.Sleep(chat, d)
		ok = "⏰ Music will stop in " + arg + "."
	case "autoplay":
		var on bool
		on, err = b.player.ToggleAutoplay(chat)
		ok = "📻 Autoplay off."
		if on {
			ok = "📻 Autoplay on."
		}
	case "skip":
		b.player.SkipN(chat, max(n, 1))
		ok = "⏭ Skipped."
	case "stop":
		b.player.Stop(chat)
		ok = "⏹ Stopped."
	case "shuffle":
		err, ok = b.player.Shuffle(chat), "🔀 Queue shuffled."
	case "loop":
		if numErr != nil || n < 0 || n > 10 {
			return "Usage: /loop 0-10"
		}
		err, ok = b.player.Loop(chat, n), fmt.Sprintf("🔁 Loop set to %d.", n)
	case "remove":
		if numErr != nil {
			return "Usage: /remove 2"
		}
		err, ok = b.player.Remove(chat, n), "🗑 Removed."
	case "seek", "seekback":
		if numErr != nil || n <= 0 || n > 3600 {
			return "Usage: /" + cmd + " 30"
		}
		ms := int64(n) * 1000
		if cmd == "seekback" {
			ms = -ms
		}
		err, ok = b.player.Seek(chat, ms), "⏩ Done."
	default:
		err = errors.New("unknown command")
	}
	if err != nil {
		return "❌ " + err.Error()
	}
	return ok
}

func (b *Bot) music(ctx context.Context, m *telegram.Message, cmd string) error {
	// downloads are slow, so drop the 30s limit
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
	defer cancel()
	reply := func(text string) error {
		_, err := b.tg.SendRich(ctx, m, "<p>"+html.EscapeString(text)+"</p>", text)
		return err
	}
	if b.player == nil {
		return reply("Assistant is offline.")
	}
	if !strings.HasPrefix(strconv.FormatInt(m.Chat.ID, 10), "-100") {
		return reply("Use this command in a group.")
	}
	_, arg, _ := strings.Cut(strings.TrimSpace(m.Text), " ")
	arg = strings.TrimSpace(arg)

	if cmd == "queue" {
		titles, err := b.player.Queue(m.Chat.ID)
		if err != nil {
			return reply("The queue is empty.")
		}
		var h strings.Builder
		h.WriteString("<h3>🎶 Queue</h3><table bordered><tr><th>#</th><th>Song</th></tr>")
		for i, t := range titles {
			pos := strconv.Itoa(i)
			if i == 0 {
				pos = "▶️"
			}
			fmt.Fprintf(&h, "<tr><td>%s</td><td>%s</td></tr>", pos, html.EscapeString(t))
		}
		h.WriteString("</table>")
		_, err = b.tg.SendRich(ctx, m, h.String(), strings.Join(titles, "\n"))
		return err
	}
	if cmd != "play" && cmd != "playforce" {
		if !b.canControl(ctx, m.Chat.ID, m.From.ID) {
			return reply("Only admins and DJs can do that.")
		}
		return reply(b.control(m.Chat.ID, cmd, arg))
	}
	if cmd == "playforce" && !b.canControl(ctx, m.Chat.ID, m.From.ID) {
		return reply("Only admins and DJs can do that.")
	}
	if arg == "" {
		return reply("Usage: /play song name or YouTube link")
	}
	if tooFast(m.From.ID) {
		return reply("Slow down, try again in a few seconds.")
	}
	if _, err := b.player.Queue(m.Chat.ID); err != nil && b.player.ActiveCalls() >= maxCalls() {
		return reply("The bot is busy, try again later.")
	}
	start := time.Now()
	id, err := b.tg.SendRich(ctx, m, "<p>🔎 Searching...</p>", "Searching...")
	if err != nil {
		return err
	}
	song, pos, err := b.player.Play(m.Chat.ID, arg)
	var text string
	var markup []any
	switch {
	case err != nil:
		slog.Error("play failed", "chat", m.Chat.ID, "error", err)
		text = "❌ " + err.Error()
		b.logGroup(ctx, fmt.Sprintf("Play failed in %d: %v", m.Chat.ID, err))
	case pos > 0 && cmd == "playforce":
		b.player.Force(m.Chat.ID, pos)
		text = "⏭ Now playing: " + song.Title
		markup = []any{controls}
	case pos > 0:
		text = "➕ Queued #" + strconv.Itoa(pos) + ": " + song.Title
	default:
		text = "▶️ Now playing: " + song.Title + " (" + time.Since(start).Round(100*time.Millisecond).String() + ")"
		markup = []any{controls}
	}
	return b.tg.EditRich(ctx, m.Chat.ID, id, "<p>"+html.EscapeString(text)+"</p>", markup...)
}

// button handles taps on the player buttons.
func (b *Bot) button(ctx context.Context, q *telegram.Callback) error {
	answer := "Only admins can do that."
	if q.Message == nil || b.player == nil {
		answer = "Not available."
	} else if b.canControl(ctx, q.Message.Chat.ID, q.From.ID) {
		answer = b.control(q.Message.Chat.ID, q.Data, "")
	}
	return b.tg.Call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": q.ID, "text": answer}, nil)
}

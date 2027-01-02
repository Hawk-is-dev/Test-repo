package bot

import (
	"context"
	"fmt"
	"html"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"music-bot/internal/telegram"
)

var lastPlay sync.Map // user ID -> time.Time

// tooFast allows one /play per user every 5 seconds.
func tooFast(user int64) bool {
	if v, ok := lastPlay.Load(user); ok && time.Since(v.(time.Time)) < 5*time.Second {
		return true
	}
	lastPlay.Store(user, time.Now())
	return false
}

func maxCalls() int {
	if n, err := strconv.Atoi(os.Getenv("MAX_CALLS")); err == nil && n > 0 {
		return n
	}
	return 10
}

func (b *Bot) logGroup(ctx context.Context, text string) {
	if id, err := strconv.ParseInt(strings.TrimSpace(os.Getenv("LOG_GROUP_ID")), 10, 64); err == nil {
		b.say(ctx, id, html.EscapeString(text))
	}
}

func (b *Bot) canControl(ctx context.Context, chat, user int64) bool {
	return !b.db.Banned(user) && (b.isAdmin(ctx, chat, user) || b.db.IsDJ(chat, user))
}

// safety handles bans, DJs and owner commands. true means the message is done.
func (b *Bot) safety(ctx context.Context, m *telegram.Message, cmd string) bool {
	if cmd == "" {
		return false
	}
	if b.db.Banned(m.From.ID) {
		return true
	}
	if m.Chat.ID < 0 && b.db.AddGroup(m.Chat.ID) {
		b.logGroup(ctx, fmt.Sprintf("New group: %s (%d)", m.Chat.Title, m.Chat.ID))
	}
	arg := ""
	if f := strings.Fields(m.Text); len(f) > 1 {
		arg = f[len(f)-1]
	}
	target, _ := strconv.ParseInt(arg, 10, 64)
	if m.ReplyTo != nil {
		target = m.ReplyTo.From.ID
	}

	switch cmd {
	case "dj":
		f := strings.Fields(m.Text)
		switch {
		case m.Chat.ID > 0 || !b.isAdmin(ctx, m.Chat.ID, m.From.ID):
			b.say(ctx, m.Chat.ID, "Only group admins can do that.")
		case !b.db.On():
			b.say(ctx, m.Chat.ID, "DJ needs the database.")
		case len(f) < 2 || (f[1] != "add" && f[1] != "remove") || target == 0:
			b.say(ctx, m.Chat.ID, "Reply to a user with /dj add or /dj remove")
		case b.db.SetDJ(m.Chat.ID, target, f[1] == "add") != nil:
			b.say(ctx, m.Chat.ID, "Could not save, try again.")
		default:
			b.say(ctx, m.Chat.ID, "DJ list updated.")
		}
		return true
	case "gban", "ungban", "broadcast", "gstats":
		owner, _ := strconv.ParseInt(strings.TrimSpace(os.Getenv("OWNER_ID")), 10, 64)
		if m.From.ID != owner {
			return true
		}
		switch cmd {
		case "gstats":
			calls := 0
			if b.player != nil {
				calls = b.player.ActiveCalls()
			}
			b.say(ctx, m.Chat.ID, fmt.Sprintf("Groups: %d\nActive calls: %d", len(b.db.Groups()), calls))
		case "broadcast":
			_, text, _ := strings.Cut(m.Text, " ")
			if text = strings.TrimSpace(text); text == "" {
				b.say(ctx, m.Chat.ID, "Usage: /broadcast your message")
				return true
			}
			go b.broadcast(m.Chat.ID, text)
		default:
			if target == 0 || target == owner {
				b.say(ctx, m.Chat.ID, "Reply to a user or give a user ID.")
			} else if b.db.SetBan(target, cmd == "gban") != nil {
				b.say(ctx, m.Chat.ID, "Could not save, it will be lost on restart.")
			} else {
				b.say(ctx, m.Chat.ID, "Done.")
			}
		}
		return true
	}
	return false
}

func (b *Bot) broadcast(from int64, text string) {
	ctx := context.Background()
	sent := 0
	for _, id := range b.db.Groups() {
		if b.tg.Call(ctx, "sendMessage", map[string]any{"chat_id": id, "text": text}, nil) == nil {
			sent++
		}
		time.Sleep(100 * time.Millisecond) // stay under Telegram limits
	}
	b.say(ctx, from, fmt.Sprintf("Broadcast sent to %d groups.", sent))
}

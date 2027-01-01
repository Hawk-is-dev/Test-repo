package bot

import (
	"context"
	"errors"
	"html"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	gg "github.com/amarnathcjd/gogram/telegram"

	"music-bot/internal/telegram"
)

var (
	loginMu sync.Mutex
	inbox   chan string // nil matlab koi login nahi chal raha
)

func isOwner(m *telegram.Message) bool {
	id, err := strconv.ParseInt(strings.TrimSpace(os.Getenv("OWNER_ID")), 10, 64)
	// sirf owner, aur sirf private chat
	return err == nil && m.From.ID == id && m.Chat.ID == id
}

func (b *Bot) say(ctx context.Context, chat int64, text string) int64 {
	var sent telegram.Message
	_ = b.tg.Call(ctx, "sendMessage", map[string]any{"chat_id": chat, "text": text, "parse_mode": "HTML"}, &sent)
	return sent.ID
}

func (b *Bot) del(ctx context.Context, chat, id int64) {
	_ = b.tg.Call(ctx, "deleteMessage", map[string]any{"chat_id": chat, "message_id": id}, nil)
}

// admin owner ke panel wale messages sambhalta hai. true matlab message use ho gaya.
func (b *Bot) admin(ctx context.Context, m *telegram.Message) bool {
	if !isOwner(m) {
		return false
	}
	chat := m.Chat.ID
	loginMu.Lock()
	defer loginMu.Unlock()
	switch b.command(m.Text) {
	case "admin":
		b.say(ctx, chat, "<b>Admin panel</b>\n/genstring - create assistant session string\n/cancel - cancel")
	case "genstring":
		if inbox != nil {
			b.say(ctx, chat, "A login is already running. Send /cancel.")
			return true
		}
		inbox = make(chan string, 1)
		go b.login(chat, inbox)
	case "cancel":
		if inbox != nil {
			close(inbox)
			inbox = nil
		}
		b.say(ctx, chat, "Cancelled.")
	case "":
		if inbox == nil {
			return false
		}
		b.del(ctx, chat, m.ID) // number, OTP, password chat mein na rahein
		select {
		case inbox <- strings.TrimSpace(m.Text):
		default:
		}
	default:
		return false
	}
	return true
}

func (b *Bot) login(chat int64, in chan string) {
	ctx := context.Background()
	defer func() {
		if r := recover(); r != nil {
			b.say(ctx, chat, "Login crashed, send /genstring again.")
		}
		loginMu.Lock()
		if inbox == in {
			inbox = nil
		}
		loginMu.Unlock()
	}()
	ask := func(q string) (string, error) {
		b.say(ctx, chat, q)
		select {
		case v, ok := <-in:
			if !ok {
				return "", errors.New("cancel")
			}
			return v, nil
		case <-time.After(3 * time.Minute):
			return "", errors.New("timed out")
		}
	}
	fail := func(err error) { b.say(ctx, chat, "Login failed: "+html.EscapeString(err.Error())) }

	apiID, err := strconv.Atoi(strings.TrimSpace(os.Getenv("API_ID")))
	if err != nil {
		fail(errors.New("set API_ID and API_HASH"))
		return
	}
	c, err := gg.NewClient(gg.ClientConfig{AppID: int32(apiID), AppHash: strings.TrimSpace(os.Getenv("API_HASH")), MemorySession: true})
	if err != nil {
		fail(err)
		return
	}
	defer c.Stop()
	phone, err := ask("Send the assistant number, like +919876543210")
	if err != nil {
		fail(err)
		return
	}
	_, err = c.Login(phone, &gg.LoginOptions{
		CodeCallback: func() (string, error) {
			code, err := ask("Send the OTP <b>with spaces</b>, like: 1 2 3 4 5")
			return strings.ReplaceAll(code, " ", ""), err
		},
		PasswordCallback: func() (string, error) { return ask("Send the 2-step password") },
	})
	if err != nil {
		fail(err)
		return
	}
	id := b.say(ctx, chat, "SESSION_STRING (tap to copy, deleted in 2 minutes):\n\n<code>"+html.EscapeString(c.ExportSession())+"</code>")
	time.AfterFunc(2*time.Minute, func() { b.del(ctx, chat, id) })
}

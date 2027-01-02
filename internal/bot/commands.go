package bot

import (
	"context"
	"fmt"
	"runtime"
	"time"

	"music-bot/internal/telegram"
)

const helpHTML = `<h2>🎵 Music Bot</h2>
<table bordered striped>
<tr><th>Command</th><th>What it does</th></tr>
<tr><td>/play</td><td>Play a song</td></tr>
<tr><td>/playforce</td><td>Play right now (admin)</td></tr>
<tr><td>/sleep 30m</td><td>Stop after a while (admin)</td></tr>
<tr><td>/autoplay</td><td>Similar songs (admin)</td></tr>
<tr><td>/queue</td><td>Show the queue</td></tr>
<tr><td>/pause</td><td>Pause (admin)</td></tr>
<tr><td>/resume</td><td>Resume (admin)</td></tr>
<tr><td>/skip</td><td>Next song (admin)</td></tr>
<tr><td>/stop</td><td>Stop (admin)</td></tr>
<tr><td>/loop 0-10</td><td>Repeat song (admin)</td></tr>
<tr><td>/shuffle</td><td>Shuffle queue (admin)</td></tr>
<tr><td>/remove 2</td><td>Remove from queue (admin)</td></tr>
<tr><td>/seek 30</td><td>Forward seconds (admin)</td></tr>
<tr><td>/seekback 30</td><td>Back seconds (admin)</td></tr>
<tr><td>/ping</td><td>Bot speed</td></tr>
<tr><td>/stats</td><td>Bot info</td></tr>
</table>`

const helpPlain = "Commands: /play, /playforce, /sleep, /autoplay, /queue, /pause, /resume, /skip, /stop, /loop 0-10, /shuffle, /remove 2, /seek 30, /seekback 30, /ping, /stats"

func (b *Bot) handle(ctx context.Context, m *telegram.Message) error {
	// owner forwards a channel post to get the channel ID
	if isOwner(m) && m.Forward != nil && m.Forward.Chat.ID != 0 {
		b.say(ctx, m.Chat.ID, fmt.Sprintf("Channel ID: <code>%d</code>", m.Forward.Chat.ID))
		return nil
	}
	if b.admin(ctx, m) {
		return nil
	}
	if b.safety(ctx, m, b.command(m.Text)) {
		return nil
	}
	switch cmd := b.command(m.Text); cmd {
	case "play", "queue", "pause", "resume", "skip", "stop", "loop", "shuffle", "remove", "seek", "seekback", "playforce", "sleep", "autoplay":
		return b.music(ctx, m, cmd)
	case "id":
		b.say(ctx, m.Chat.ID, fmt.Sprintf("Your ID: <code>%d</code>", m.From.ID))
		return nil
	case "start", "help":
		_, err := b.tg.SendRich(ctx, m, helpHTML, helpPlain)
		return err
	case "ping":
		start := time.Now()
		id, err := b.tg.SendRich(ctx, m, "<p>Pinging...</p>", "Pinging...")
		if err != nil {
			return err
		}
		ms := time.Since(start).Milliseconds()
		return b.tg.EditRich(ctx, m.Chat.ID, id, fmt.Sprintf("<h3>🏓 Pong</h3><p><b>%d ms</b></p>", ms))
	case "stats":
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		up := time.Since(b.started).Round(time.Second)
		ram := mem.Sys / 1024 / 1024
		html := fmt.Sprintf("<h3>📊 Stats</h3><table bordered><tr><td>Uptime</td><td>%s</td></tr><tr><td>RAM</td><td>%d MB</td></tr></table>", up, ram)
		_, err := b.tg.SendRich(ctx, m, html, fmt.Sprintf("Uptime %s, RAM %d MB", up, ram))
		return err
	}
	return nil
}

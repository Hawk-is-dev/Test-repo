package bot

import (
	"context"
	"log/slog"
)

// setMenu fills the "Menu" button with the command list.
func (b *Bot) setMenu(ctx context.Context) {
	list := [][2]string{
		{"play", "Play a song"}, {"queue", "Show the queue"},
		{"pause", "Pause"}, {"resume", "Resume"},
		{"skip", "Next song"}, {"stop", "Stop the music"},
		{"loop", "Repeat the song"}, {"shuffle", "Shuffle the queue"},
		{"remove", "Remove from queue"}, {"seek", "Fast-forward"},
		{"seekback", "Rewind"}, {"playforce", "Play right now"}, {"sleep", "Sleep timer"},
		{"autoplay", "Similar songs"}, {"ping", "Bot speed"},
		{"stats", "Bot info"}, {"help", "Help menu"},
	}
	var cmds []map[string]string
	for _, c := range list {
		cmds = append(cmds, map[string]string{"command": c[0], "description": c[1]})
	}
	if err := b.tg.Call(ctx, "setMyCommands", map[string]any{"commands": cmds}, nil); err != nil {
		slog.Warn("could not set command menu", "error", err)
	}
}

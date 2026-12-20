package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/aymanbagabas/go-osc52/v2"
)

// clipboardTool picks the tool that fits the session instead of the first one installed.
// A desktop box often has both wl-copy and xclip on it, and the one that does not match the session fails,
// which used to report a failed copy even though OSC 52 had already put the text on the clipboard.
// The session decides the candidates and PATH decides which of them is there,
// so a session whose tool is not installed gets nothing and the OSC 52 copy stands on its own.
func clipboardTool(goos string, env func(string) string) []string {
	var candidates [][]string
	switch {
	case goos == "darwin":
		candidates = [][]string{{"pbcopy"}}
	case env("WAYLAND_DISPLAY") != "":
		candidates = [][]string{{"wl-copy"}}
	case env("DISPLAY") != "":
		candidates = [][]string{{"xclip", "-selection", "clipboard"}, {"xsel", "--clipboard", "--input"}}
	}
	for _, tool := range candidates {
		if _, err := exec.LookPath(tool[0]); err == nil {
			return tool
		}
	}
	return nil
}

// writeOSC52 writes the copy as an OSC 52 sequence, wrapped for GNU screen, which passes on only what comes in a DCS.
func writeOSC52(w io.Writer, term, text string) {
	seq := osc52.New(text)
	if strings.HasPrefix(term, "screen") {
		seq = seq.Screen()
	}
	_, _ = seq.WriteTo(w)
}

// copyText writes an OSC 52 sequence, which reaches the local clipboard through ssh and through tmux when set-clipboard is on,
// then feeds the session's clipboard tool for the terminals that do not support OSC 52.
// OSC 52 reports nothing back, so a failing tool is not a failed copy and the error says so.
func copyText(text string) error {
	writeOSC52(os.Stdout, os.Getenv("TERM"), text)
	tool := clipboardTool(runtime.GOOS, os.Getenv)
	if tool == nil {
		return nil
	}
	// A clipboard tool serves the selection until another program takes it over and normally detaches to do that.
	// The timeout is for the one that does not, which would otherwise hold the key press forever.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool[0], tool[1:]...)
	cmd.Stdin = strings.NewReader(text)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("copied through the terminal only, %s failed: %w", tool[0], err)
	}
	return nil
}

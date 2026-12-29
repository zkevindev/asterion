package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"
	"unicode"
)

// The optional local terminal uses the same streaming code as ACP.
// Filter control sequences from model output before writing it to a live PTY.
func terminalText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

func (b *bridge) chat(in io.Reader, out io.Writer) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	b.terminal = func(text string) { fmt.Fprint(out, terminalText(text)) }
	fmt.Fprintln(out, "Asterion · Mac\n/new 新对话    /exit 退出    Ctrl+C 停止回复")
	var s *session
	lines := bufio.NewScanner(in)
	lines.Buffer(nil, 1<<20)
	for {
		fmt.Fprint(out, "\n你 › ")
		if !lines.Scan() {
			return lines.Err()
		}
		text := strings.TrimSpace(lines.Text())
		switch text {
		case "":
			continue
		case "/exit":
			return nil
		case "/new":
			s = nil
			fmt.Fprintln(out, "已开启新对话")
			continue
		}
		if s == nil {
			var id [16]byte
			if _, err := rand.Read(id[:]); err != nil {
				return err
			}
			s = &session{ID: hex.EncodeToString(id[:]), Cwd: cwd}
		}
		fmt.Fprint(out, "Asterion › ")
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		turn, cancel := context.WithTimeout(ctx, 30*time.Minute)
		err := b.prompt(turn, s, text)
		cancel()
		stop()
		if err != nil {
			fmt.Fprint(out, terminalText(err.Error()))
		}
		fmt.Fprintln(out)
	}
}

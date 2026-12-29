package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type backend struct {
	base string
	http *http.Client
}

func newBackend(base string) *backend {
	return &backend{base: base, http: &http.Client{Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (a *backend) call(ctx context.Context, path string, body obj, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var reader io.Reader
	method := "GET"
	if body != nil {
		method = "POST"
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+"/api/"+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return fmt.Errorf("Asterion is unreachable. Open Asterion on the Mac: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 && !(path == "workspaces" && resp.StatusCode == 409) {
		return fmt.Errorf("Asterion %s: HTTP %d", path, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(out)
}
func (a *backend) model(ctx context.Context) (string, error) {
	var settings struct{ Chat struct{ DefaultModel string } }
	if err := a.call(ctx, "settings", nil, &settings); err != nil {
		return "", err
	}
	if m := settings.Chat.DefaultModel; m != "" {
		return m, nil
	}
	var models struct {
		Data []struct{ ID, ProviderID string }
	}
	if err := a.call(ctx, "models", nil, &models); err != nil {
		return "", err
	}
	for _, m := range models.Data {
		if m.ProviderID != "" && m.ID != "" {
			return m.ProviderID + ":" + m.ID, nil
		}
	}
	return "", errors.New("请先在 Mac 的 Asterion 中启用聊天模型")
}

type part struct{ Type, Text string }
type message struct {
	Role  string
	Parts []part
}

func (m message) text() string {
	var s strings.Builder
	for _, v := range m.Parts {
		if v.Type == "text" {
			s.WriteString(v.Text)
		}
	}
	return s.String()
}

type row struct {
	ID, ThreadID, ParentToolCallID string
	Message                        message
}
type thread struct {
	ID, Model, Title, UpdatedAt, ParentThreadID string
	IsIncognito, IsHidden, IsArchived           bool
	Metadata                                    struct {
		GtdStatus        string
		Hidden, IsHidden bool
	}
	IsGenerating bool
	Messages     []row
}

func (a *backend) thread(ctx context.Context, id string, tail bool) (thread, error) {
	path := "threads/" + url.PathEscape(id)
	if tail {
		path += "?tail=12"
	}
	var t thread
	err := a.call(ctx, path, nil, &t)
	return t, err
}
func (a *backend) create(ctx context.Context, cwd, model, title string) (string, error) {
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return "", errors.New("Working directory unavailable")
	}
	var spaces []struct{ ID, Path string }
	if err := a.call(ctx, "workspaces", nil, &spaces); err != nil {
		return "", err
	}
	var ws string
	for _, w := range spaces {
		if filepath.Clean(w.Path) == cwd {
			ws = w.ID
			break
		}
	}
	if ws == "" {
		var w struct {
			ID        string
			Workspace struct{ ID string }
		}
		if err := a.call(ctx, "workspaces", obj{"path": cwd, "name": filepath.Base(cwd)}, &w); err != nil {
			return "", err
		}
		ws = w.ID
		if ws == "" {
			ws = w.Workspace.ID
		}
		if ws == "" {
			return "", errors.New("Missing workspace id")
		}
	}
	var t thread
	if err := a.call(ctx, "threads", obj{"title": title, "workspaceId": ws, "model": model}, &t); err != nil {
		return "", err
	}
	if t.ID == "" {
		return "", errors.New("Missing thread id")
	}
	return t.ID, nil
}

func (b *bridge) prompt(ctx context.Context, s *session, text string) error {
	a := b.api
	if b.history {
		handled, err := b.historyCommand(ctx, s, text)
		if handled || err != nil {
			return err
		}
		if s.Thread != "" {
			if err := a.listed(ctx, s.Thread); err != nil {
				return err
			}
		}
	}
	var model string
	var err error
	// Provider discovery creates ACP sessions too. Allocate an actual thread
	// only on the first user turn, and persist the mapping before sending it.
	if s.Thread == "" {
		model, err = a.model(ctx)
		if err != nil {
			return err
		}
		title := "Asterion · " + filepath.Base(s.Cwd)
		if b.history {
			title = thread{Title: strings.TrimPrefix(text, t3ToolOrigin)}.label()
		}
		s.Thread, err = a.create(ctx, s.Cwd, model, title)
		if err != nil {
			return err
		}
		if err = b.save(s); err != nil {
			s.Thread = ""
			return err
		}
	}
	before, err := a.thread(ctx, s.Thread, true)
	if err != nil {
		return err
	}
	if b.history && (before.ID != s.Thread || !before.visible()) {
		return unavailable
	}
	if before.IsGenerating {
		return errors.New("Asterion is already replying in this conversation")
	}
	if before.Model != "" {
		model = before.Model
	} else if model == "" {
		model, err = a.model(ctx)
		if err != nil {
			return err
		}
	}
	if b.history && s.View != nil && s.View.Last != "" {
		b.catchUp(s, before)
	}
	seen := map[string]bool{}
	for _, r := range before.Messages {
		seen[r.ID] = true
	}
	dial, cancel := context.WithTimeout(ctx, 10*time.Second)
	ws, _, err := websocket.Dial(dial, strings.Replace(a.base, "http:", "ws:", 1)+"/ws/threads", &websocket.DialOptions{HTTPClient: a.http})
	cancel()
	if err != nil {
		return fmt.Errorf("Asterion WebSocket: %w", err)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(32 << 20)
	body := obj{"threadId": s.Thread, "model": model, "userMessage": obj{"role": "user", "parts": []obj{{"type": "text", "text": text}}}}
	if err = wsjson.Write(ctx, ws, obj{"type": "generate_response", "data": body}); err != nil {
		return err
	}
	// A cancelled Read closes coder/websocket. Send stop first, then unblock Read.
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-finished:
			return
		case <-ctx.Done():
			stop, done := context.WithTimeout(context.Background(), 2*time.Second)
			defer done()
			_ = wsjson.Write(stop, ws, obj{"type": "stop_generation", "data": obj{"threadId": s.Thread}})
			ws.CloseNow()
		}
	}()
	var sent strings.Builder
	emit := func(chunk string) {
		sent.WriteString(chunk)
		if b.terminal != nil {
			b.terminal(chunk)
		} else {
			b.chunk(s.ID, "agent", chunk)
		}
	}
	for {
		var frame envelope
		if err = wsjson.Read(context.Background(), ws, &frame); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("Asterion stream interrupted; check the Mac before retrying: %w", err)
		}
		done, err := frame.apply(s.Thread, seen, emit)
		if err != nil {
			return err
		}
		if !done {
			continue
		}
		// A final snapshot can contain a suffix missing from the live deltas.
		// Restrict it to messages added during this turn, never replay old replies.
		after, err := a.thread(ctx, s.Thread, true)
		if err != nil {
			return err
		}
		var full strings.Builder
		for _, r := range after.Messages {
			if !seen[r.ID] && r.Message.Role == "assistant" && r.ParentToolCallID == "" {
				full.WriteString(r.Message.text())
			}
		}
		if rest, ok := strings.CutPrefix(full.String(), sent.String()); ok && rest != "" {
			emit(rest)
		}
		if sent.Len() == 0 {
			return errors.New("Asterion returned no text. Check the model and permissions on the Mac")
		}
		if b.history {
			if s.View == nil {
				s.View = &historyView{}
			}
			s.View.remember(after)
			if err := b.save(s); err != nil {
				return err
			}
		}
		return nil
	}
}

// The threads socket also carries unrelated progress and UI frames with
// incompatible "message" fields. Decode only the event types we consume.
type envelope struct {
	Type string
	Data json.RawMessage
}

func (f envelope) apply(id string, old map[string]bool, emit func(string)) (bool, error) {
	switch f.Type {
	case "message_added", "message_delta", "thread_generating", "generation_error", "error":
	default:
		return false, nil
	}
	e := event{Type: f.Type}
	if err := json.Unmarshal(f.Data, &e.Data); err != nil {
		return false, fmt.Errorf("invalid Asterion %s frame: %w", f.Type, err)
	}
	return e.apply(id, old, emit)
}

type event struct {
	Type string
	Data struct {
		row
		Reason, Error string
		IsGenerating  *bool
		Deltas        []struct {
			Type, Text, PartType, ParentToolCallID string
			Part                                   part
		}
	}
}

func (e event) apply(id string, old map[string]bool, emit func(string)) (bool, error) {
	d := e.Data
	if d.ParentToolCallID != "" {
		return false, nil
	}
	if e.Type == "error" && d.ThreadID == "" {
		return false, errors.New("Asterion rejected the request: " + d.Error)
	}
	if e.Type == "thread_generating" {
		return d.ID == id && d.IsGenerating != nil && !*d.IsGenerating && d.Reason != "reset", nil
	}
	if d.ThreadID != id {
		return false, nil
	}
	switch e.Type {
	case "generation_error", "error":
		return false, errors.New("Asterion: " + d.Error)
	case "message_added":
		if d.Message.Role == "assistant" && !old[d.ID] {
			emit(d.Message.text())
		}
	case "message_delta":
		for _, v := range d.Deltas {
			if v.ParentToolCallID != "" {
				continue
			}
			switch v.Type {
			case "text_append":
				if v.PartType == "text" || v.PartType == "" {
					emit(v.Text)
				}
			case "part_add":
				if v.Part.Type == "text" {
					emit(v.Part.Text)
				}
			}
		}
	}
	return false, nil
}

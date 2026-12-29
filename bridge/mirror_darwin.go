package main

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Pinned client versions expose the local ACP ID only in their projection.
// Read just the IDs and state, never credentials or journal message bodies.
// All mutations go through client commands so connected phones receive events.
type nativeLink struct {
	Client, ACP  string
	Idle, Picker int
}

const t3Links = `SELECT t.thread_id AS client,
json_extract(p.payload_json,'$.nativeThreadRef.nativeId') AS acp,
(t.archived_at IS NULL AND t.deleted_at IS NULL AND p.status='idle') AS idle,
(t.title='Alma · 历史对话') AS picker
FROM orchestration_v2_projection_threads t
JOIN orchestration_v2_projection_provider_threads p ON p.provider_thread_id=t.active_provider_thread_id
WHERE p.provider_instance_id='acpRegistry_asterion'`
const orcaLinks = `SELECT session_id AS client,
json_extract(record_json,'$.providerHandleChain[#-1].handle.nativeId') AS acp,
(json_extract(record_json,'$.lastTurn.state')='settled' AND EXISTS
(SELECT 1 FROM agent_session_tabs t WHERE t.session_id=r.session_id)) AS idle,
(json_extract(record_json,'$.conversationName')='Alma · 历史对话') AS picker
FROM agent_session_records r WHERE json_extract(record_json,'$.provider')='opencode'`

type nativeChat struct {
	nativeLink
	s *session
}

func (h mobileHost) links(ctx context.Context) (map[string]nativeChat, error) {
	db, sql := "userdata/statev2.sqlite", t3Links
	if h.kind == "orca" {
		db, sql = "agent-session-domain.db", orcaLinks
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/sqlite3", "-readonly", "-json", "-cmd", ".timeout 800", filepath.Join(h.home, "data", db), sql)
	raw, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var rows []nativeLink
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &rows); err != nil {
			return nil, err
		}
	}
	b := bridge{history: true, dir: filepath.Join(h.home, ".local", "share", "asterion-bridge", "sessions", h.portArg())}
	links := map[string]nativeChat{}
	for _, r := range rows {
		if r.Client == "" || r.Picker != 0 {
			continue
		}
		s := b.read(r.ACP)
		if s == nil || s.Thread == "" || filepath.Clean(s.Cwd) != filepath.Clean(h.work) {
			continue
		}
		if prev, ok := links[s.Thread]; !ok || prev.Idle < r.Idle {
			links[s.Thread] = nativeChat{r, s}
		}
	}
	return links, nil
}

func (h mobileHost) publishChat(ctx context.Context, t thread, link nativeChat, ref string) error {
	msg := syncPrefix + ref
	if link.Client != "" {
		if h.kind == "t3" {
			return h.command(ctx, "thread", "send", link.Client, msg, "--wait", "--json").Run()
		}
		return h.command(ctx, "agent", "send", link.Client, msg, "--json").Run()
	}
	if t.Title == "Asterion · Asterion" {
		for _, r := range t.Messages {
			if text := chatText(t.ID, r); r.Message.Role == "user" && text != "" {
				t.Title = strings.TrimPrefix(text, t3ToolOrigin)
				break
			}
		}
	}
	title := "Alma · " + t.label()
	if h.kind == "t3" {
		for _, model := range []string{"default", "asterion"} {
			out, err := h.command(ctx, "thread", "start", "--provider", instance, "--model", model, "--title", title, "--json", "--wait", ".", msg).CombinedOutput()
			if err == nil || !strings.Contains(string(out), "not advertised by provider") {
				return err
			}
		}
		return errors.New("无法启动 T3 对话")
	}
	if !strings.HasPrefix(h.selector, "id:") {
		return errors.New("缺少 Orca 主工作区")
	}
	var tab struct {
		Result struct {
			Outcome struct{ Kind, SessionID string }
		}
	}
	err := h.query(ctx, &tab, "agent", "launch", "--agent", "opencode", "--surface", "chat", "--worktree", h.selector, "--prompt", msg, "--json")
	outcome := tab.Result.Outcome
	if err != nil || outcome.Kind != "structured" || outcome.SessionID == "" {
		return errors.New("无法建立 Orca 聊天")
	}
	return h.command(ctx, "chat", "rename", "--session", outcome.SessionID, "--name", title, "--json").Run()
}

type syncPoint struct {
	version string
	retry   time.Time
}

// Process settled turns in order. The clients retain their own transcripts.
// Never feed a control message into a busy session or an approval request.
func (h mobileHost) reconcile(ctx context.Context, a *backend, seen map[string]syncPoint) error {
	catalog, err := a.catalog(ctx)
	if err != nil {
		return err
	}
	var pending []thread
	var lastErr error
	for _, t := range catalog {
		p, ok := seen[t.ID]
		if ok && p.version == "" && time.Now().Before(p.retry) {
			lastErr = errors.New("等待同步重试")
		}
		if t.IsGenerating || (ok && (time.Now().Before(p.retry) || (p.version != "" && p.version == t.UpdatedAt))) {
			continue
		}
		pending = append(pending, t)
	}
	if len(pending) == 0 {
		return lastErr
	}
	links, err := h.links(ctx)
	if err != nil {
		return err
	}
	for i := len(pending) - 1; i >= 0; i-- {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		row := pending[i]
		l, ok := links[row.ID]
		if ok && l.Idle == 0 {
			continue
		}
		t, err := a.thread(ctx, row.ID, true)
		if err != nil {
			lastErr = err
			continue
		}
		if !t.visible() || t.ID != row.ID || t.IsGenerating {
			continue
		}
		if len(t.Messages) == 0 || (ok && l.s.View.matches(t)) {
			seen[row.ID] = syncPoint{version: row.UpdatedAt}
			continue
		}
		// Query again before creating: a phone may have bound this thread while
		// the desktop was generating or while other entries were being imported.
		if !ok {
			fresh, err := h.links(ctx)
			if err != nil {
				return err
			}
			if _, exists := fresh[row.ID]; exists {
				continue
			}
		}
		op, done := context.WithTimeout(ctx, 20*time.Second)
		err = h.publishChat(op, t, l, a.reference(row.ID))
		done()
		if err != nil {
			lastErr = err
			seen[row.ID] = syncPoint{retry: time.Now().Add(30 * time.Second)}
			continue
		}
		// Orca accepts the message before its ACP worker commits the cursor.
		seen[row.ID] = syncPoint{version: row.UpdatedAt, retry: time.Now().Add(time.Second)}
	}
	return lastErr
}

func (h mobileHost) mirror(ctx context.Context, a *backend, report func(bool)) {
	seen := map[string]syncPoint{}
	for ctx.Err() == nil {
		err := h.reconcile(ctx, a, seen)
		if ctx.Err() != nil {
			return
		}
		report(err == nil)
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

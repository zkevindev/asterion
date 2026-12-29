// Asterion Bridge exposes a local Asterion desktop session as an ACP v1 agent.
// Only newline-delimited JSON-RPC belongs on stdout.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type obj = map[string]any
type request struct {
	ID     json.RawMessage
	Method string
	Params struct {
		SessionID, Cwd, ModelID string
		Prompt                  []struct{ Type, Text string }
	}
}
type session struct {
	View   *historyView `json:"view,omitempty"`
	ID     string       `json:"sessionId"`
	Cwd    string       `json:"cwd"`
	Thread string       `json:"threadId"`
}
type bridge struct {
	history  bool
	api      *backend
	terminal func(string)
	dir      string
	out      *json.Encoder
	writeMu  sync.Mutex
	mu       sync.Mutex
	sessions map[string]*session
	active   map[string]context.CancelFunc
	wg       sync.WaitGroup
}

func main() {
	mobile := flag.String("mobile", "", "Asterion desktop control channel (t3 or orca)")
	owner := flag.Int("owner", 0, "lifetime of a managed chat terminal")
	chat := flag.Bool("chat", false, "interactive Asterion terminal")
	port := flag.Int("port", 23461, "Asterion loopback port")
	check := flag.Bool("check", false, "check server and default model, then exit")
	history := flag.Bool("alma-history", false, "enable shared Alma history for managed mobile clients")
	flag.Parse()
	if *port < 1 || *port > 65535 {
		fmt.Fprintln(os.Stderr, "invalid port")
		os.Exit(2)
	}
	api := newBackend(fmt.Sprintf("http://127.0.0.1:%d", *port))
	if *check {
		model, err := api.model(context.Background())
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("Asterion ready:", model)
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	b := &bridge{history: *history, dir: filepath.Join(home, ".local", "share", "asterion-bridge", "sessions", fmt.Sprint(*port)), api: api}
	switch {
	case *mobile != "":
		err = runMobile(*mobile, *port, api)
	case *chat:
		if *owner > 1 {
			go watchOwner(*owner)
		}
		err = b.chat(os.Stdin, os.Stdout)
	default:
		err = b.serve(os.Stdin, os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func (b *bridge) send(v obj) {
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	if err := b.out.Encode(v); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
}
func (b *bridge) reply(id json.RawMessage, result any) {
	if id != nil {
		b.send(obj{"jsonrpc": "2.0", "id": id, "result": result})
	}
}
func (b *bridge) fail(id json.RawMessage, code int, msg string) {
	b.send(obj{"jsonrpc": "2.0", "id": id, "error": obj{"code": code, "message": msg}})
}
func (b *bridge) chunk(id, role, text string) {
	if text == "" {
		return
	}
	b.send(obj{"jsonrpc": "2.0", "method": "session/update", "params": obj{"sessionId": id, "update": obj{"sessionUpdate": role + "_message_chunk", "content": obj{"type": "text", "text": text}}}})
}
func (b *bridge) serve(in io.Reader, out io.Writer) error {
	b.out = json.NewEncoder(out)
	b.sessions = map[string]*session{}
	b.active = map[string]context.CancelFunc{}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); b.wg.Wait() }()
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 65536), 16<<20)
	for sc.Scan() {
		var r request
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			b.fail(nil, -32700, "Invalid JSON-RPC request")
			continue
		}
		if r.Method == "" {
			continue
		}
		b.handle(ctx, r)
	}
	return sc.Err()
}

func (b *bridge) handle(ctx context.Context, r request) {
	p := r.Params
	id := p.SessionID
	b.mu.Lock()
	defer b.mu.Unlock()
	if r.Method == "session/cancel" {
		if stop := b.active[id]; stop != nil {
			stop()
		}
		b.reply(r.ID, obj{})
		return
	}
	if r.ID == nil {
		return
	}
	models := obj{"availableModels": []obj{{"modelId": "asterion", "name": "Asterion (Mac default)"}}, "currentModelId": "asterion"}
	switch r.Method {
	case "initialize":
		b.reply(r.ID, obj{"protocolVersion": 1, "agentInfo": obj{"name": "asterion-bridge", "title": "Asterion", "version": "0.1.0"}, "agentCapabilities": obj{"loadSession": true, "sessionCapabilities": obj{"resume": obj{}, "list": obj{}, "close": obj{}}}, "authMethods": []any{}})
	case "session/new":
		if !filepath.IsAbs(p.Cwd) {
			b.fail(r.ID, -32602, "Absolute working directory required")
			return
		}
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			b.fail(r.ID, -32603, "Cannot create session")
			return
		}
		id = hex.EncodeToString(raw)
		b.sessions[id] = &session{ID: id, Cwd: filepath.Clean(p.Cwd)}
		b.reply(r.ID, obj{"sessionId": id, "models": models})
	case "session/list":
		if b.history {
			cwd := p.Cwd
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			if !filepath.IsAbs(cwd) {
				b.fail(r.ID, -32602, "Absolute working directory required")
				return
			}
			chats, err := b.api.catalog(ctx)
			if err != nil {
				b.fail(r.ID, -32000, err.Error())
				return
			}
			list := make([]obj, 0, len(chats))
			for _, t := range chats {
				entry := obj{"sessionId": catalogID(filepath.Clean(cwd), t.ID), "cwd": filepath.Clean(cwd), "title": t.label()}
				if _, err := time.Parse(time.RFC3339, t.UpdatedAt); err == nil {
					entry["updatedAt"] = t.UpdatedAt
				}
				list = append(list, entry)
			}
			b.reply(r.ID, obj{"sessions": list})
			return
		}
		list := []obj{}
		entries, _ := os.ReadDir(b.dir)
		for _, e := range entries {
			s := b.read(strings.TrimSuffix(e.Name(), ".json"))
			if s != nil && (p.Cwd == "" || filepath.Clean(p.Cwd) == s.Cwd) {
				list = append(list, obj{"sessionId": s.ID, "cwd": s.Cwd, "title": "Asterion · " + filepath.Base(s.Cwd) + " · " + s.ID[:6]})
			}
		}
		b.reply(r.ID, obj{"sessions": list})
	case "session/load", "session/resume":
		if b.active[id] != nil {
			b.fail(r.ID, -32000, "Session busy")
			return
		}
		s := b.sessions[id]
		if s == nil {
			s = b.read(id)
		}
		if s == nil && b.history && filepath.IsAbs(p.Cwd) && strings.HasPrefix(id, "alma-") {
			cwd := filepath.Clean(p.Cwd)
			chats, err := b.api.catalog(ctx)
			if err != nil {
				b.fail(r.ID, -32000, err.Error())
				return
			}
			for _, t := range chats {
				if id == catalogID(cwd, t.ID) {
					s = &session{ID: id, Cwd: cwd, Thread: t.ID}
					break
				}
			}
		}
		if s == nil || s.Cwd != filepath.Clean(p.Cwd) {
			b.fail(r.ID, -32602, "Unknown session in this workspace")
			return
		}
		if b.history && s.Thread != "" && !s.imported() {
			if err := b.api.listed(ctx, s.Thread); err != nil {
				b.fail(r.ID, -32000, err.Error())
				return
			}
		}
		if s.Thread != "" && r.Method == "session/load" {
			t, err := b.api.thread(ctx, s.Thread, false)
			if err != nil {
				b.fail(r.ID, -32000, err.Error())
				return
			}
			if b.history && (t.ID != s.Thread || !t.visible()) {
				b.fail(r.ID, -32000, unavailable.Error())
				return
			}
			for _, row := range t.Messages {
				if row.ParentToolCallID != "" || (row.ThreadID != "" && row.ThreadID != s.Thread) {
					continue
				}
				role := row.Message.Role
				if role == "assistant" {
					role = "agent"
				} else if role != "user" {
					continue
				}
				b.chunk(id, role, row.Message.text())
			}
		}
		b.sessions[id] = s
		b.reply(r.ID, obj{"models": models})
	case "session/close":
		if stop := b.active[id]; stop != nil {
			stop()
		}
		delete(b.sessions, id)
		b.reply(r.ID, obj{})
	case "session/set_model":
		if b.sessions[id] == nil || p.ModelID != "asterion" {
			b.fail(r.ID, -32602, "Unknown session or model")
			return
		}
		b.reply(r.ID, obj{})
	case "session/prompt":
		s := b.sessions[id]
		if s == nil {
			b.fail(r.ID, -32602, "Open a session first")
			return
		}
		if b.active[id] != nil {
			b.fail(r.ID, -32000, "Session busy")
			return
		}
		var texts []string
		for _, v := range p.Prompt {
			if v.Type != "text" {
				b.fail(r.ID, -32602, "Only text prompts are supported")
				return
			}
			texts = append(texts, v.Text)
		}
		text := strings.Join(texts, "\n")
		if b.history {
			text = mobileInput(texts)
		}
		if strings.TrimSpace(text) == "" {
			b.fail(r.ID, -32602, "Empty prompt")
			return
		}
		turn, stop := context.WithTimeout(ctx, 30*time.Minute)
		b.active[id] = stop
		b.wg.Add(1)
		go func() {
			defer b.wg.Done()
			defer stop()
			err := b.prompt(turn, s, text)
			b.mu.Lock()
			defer b.mu.Unlock()
			delete(b.active, id)
			switch {
			case errors.Is(turn.Err(), context.Canceled):
				b.reply(r.ID, obj{"stopReason": "cancelled"})
			case err != nil:
				b.fail(r.ID, -32000, err.Error())
			default:
				b.reply(r.ID, obj{"stopReason": "end_turn"})
			}
		}()
	default:
		b.fail(r.ID, -32601, "Method not found")
	}
}

// Only sessions created by this bridge can be loaded. Never turn an ACP
// session id into an arbitrary Asterion thread id or filesystem path.
func (b *bridge) read(id string) *session {
	if len(id) != 32 {
		return nil
	}
	if _, err := hex.DecodeString(id); err != nil {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(b.dir, id+".json"))
	var s session
	if err != nil || json.Unmarshal(raw, &s) != nil || s.ID != id || (s.Thread == "" && (!b.history || s.View == nil)) {
		return nil
	}
	return &s
}
func (b *bridge) save(s *session) error {
	// Imported ACP IDs are derived from the live list, never used as filenames.
	if s.imported() {
		return nil
	}
	if err := os.MkdirAll(b.dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(b.dir, ".session-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(s)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(b.dir, s.ID+".json"))
}

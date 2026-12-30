package main

import (
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise the actual T3 CLI and Orca native chat against an isolated Alma fixture.
// No credentials, device pairing, real chat content or model calls are needed.
func TestMobileHistoryIntegration(t *testing.T) {
	exe, cache := os.Getenv("BRIDGE_TEST_EXE"), os.Getenv("BRIDGE_TEST_COMPONENTS")
	if exe == "" || cache == "" {
		t.Skip("requires built bridge and local component cache")
	}
	var changed atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enc := json.NewEncoder(w)
		tr := obj{"id": "source", "title": "Desktop fixture", "model": "original"}
		switch r.URL.Path {
		case "/api/settings":
			enc.Encode(obj{"chat": obj{"defaultModel": "fallback"}})
		case "/api/threads":
			if r.Method != "GET" {
				t.Error("unexpected create")
			}
			enc.Encode([]obj{tr})
		case "/api/threads/source":
			tr["messages"] = []obj{{"id": "a", "message": obj{"role": "user", "parts": []obj{{"type": "text", "text": "old-question"}}}}, {"id": "b", "message": obj{"role": "assistant", "parts": []obj{{"type": "text", "text": "old-answer"}}}}}
			if changed.Load() {
				tr["messages"] = append(tr["messages"].([]obj), obj{"id": "other", "message": obj{"role": "assistant", "parts": []obj{{"type": "text", "text": "remote-update"}}}})
			}
			enc.Encode(tr)
		case "/ws/threads":
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer c.CloseNow()
			var f struct {
				Data struct {
					ThreadID, Model string
					UserMessage     message
				}
			}
			ctx := r.Context()
			if err := wsjson.Read(ctx, c, &f); err != nil || f.Data.ThreadID != "source" || f.Data.Model != "original" || strings.TrimPrefix(f.Data.UserMessage.text(), t3ToolOrigin) != "follow-up" {
				t.Error("bad continuation", err, f)
				return
			}
			wsjson.Write(ctx, c, obj{"type": "message_added", "data": obj{"threadId": "source", "id": "c", "message": obj{"role": "assistant", "parts": []obj{{"type": "text", "text": "new-answer"}}}}})
			wsjson.Write(ctx, c, obj{"type": "thread_generating", "data": obj{"id": "source", "isGenerating": false}})
		default:
			t.Error("unexpected request", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	for _, kind := range []string{"t3", "orca"} {
		t.Run(kind, func(t *testing.T) {
			changed.Store(false)
			home, err := os.MkdirTemp("/private/tmp", "bs-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(home)
			h := mobileHost{kind: kind, component: componentPath(cache, kind), home: home, work: filepath.Join(home, "Asterion"), exe: exe, port: srv.Listener.Addr().(*net.TCPAddr).Port, ip: "127.0.0.1"}
			if err := os.Mkdir(h.work, 0700); err != nil {
				t.Fatal(err)
			}
			l, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			h.address = l.Addr().String()
			l.Close()
			if kind == "t3" {
				if err := h.configureT3(); err != nil {
					t.Fatal(err)
				}
			}
			ctx, stop := context.WithTimeout(context.Background(), 70*time.Second)
			defer stop()
			cmd := h.server(ctx)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { stop(); _ = cmd.Wait() }()
			for ctx.Err() == nil {
				conn, err := net.DialTimeout("tcp4", h.address, time.Second)
				if err == nil {
					conn.Close()
					break
				}
				time.Sleep(150 * time.Millisecond)
			}
			if kind == "orca" {
				old := shellArg(filepath.Join(home, "plugins/asterion-bridge/runtime/asterion-bridge")) + " --port 23001 --alma-history"
				if err := h.orcaSetting(ctx, "settings.mutateAgentLaunch", obj{"type": "command", "agent": "opencode", "value": old}, nil); err != nil {
					t.Fatal(err)
				}
			}
			if err := h.prepare(ctx); err != nil {
				t.Fatal(err)
			}
			run := func(args ...string) string {
				out, err := h.command(ctx, args...).CombinedOutput()
				if err != nil {
					t.Fatalf("%v: %v %.1000s", args, err, out)
				}
				return string(out)
			}
			state := h.presence(ctx, cmd.Process.Pid)
			if state.Connections == nil || state.Records == nil || *state.Records != 0 {
				t.Errorf("unexpected presence: %+v", state)
			}
			if kind == "t3" {
				h.prepareHistory(ctx)
				h.prepareHistory(ctx)
				var threads []struct{ ThreadID, Title string }
				if err := json.Unmarshal([]byte(run("thread", "list", "--project", ".", "--json")), &threads); err != nil || len(threads) != 1 || threads[0].Title != "Alma · 历史对话" {
					t.Fatal("history entry", err, len(threads))
				}
				r := threads[0]
				out := run("thread", "show", r.ThreadID, "--json", "--messages", "10")
				if !strings.Contains(out, "Desktop fixture") {
					t.Fatalf("missing T3 catalog: %.550s", out)
				}
				for _, pair := range [][2]string{{"打开 1", "old-answer"}, {"follow-up", "new-answer"}} {
					out = run("thread", "send", r.ThreadID, pair[0], "--wait", "--json")
					if !strings.Contains(out, pair[1]) {
						t.Fatal(out)
					}
				}
				created := run("thread", "start", "--wait", "--json", ".", "列表")
				if !strings.Contains(created, "Desktop fixture") {
					t.Fatal("default T3 provider unavailable")
				}

			} else {
				var id string
				if err := h.prepare(ctx); err != nil {
					t.Fatal(err)
				}
				for _, pair := range [][2]string{{"", "Desktop fixture"}, {"打开 1", "old-answer"}, {"follow-up", "new-answer"}} {
					if pair[0] != "" {
						run("agent", "send", id, pair[0], "--json")
					}
					for i := 0; i < 14; i++ {
						var list struct {
							Result struct {
								Agents []struct{ OrcaSessionID, Title, LastAssistantMessage, Kind string }
							}
						}
						data := run("agent", "list", "--json")
						if err := json.Unmarshal([]byte(data), &list); err != nil || len(list.Result.Agents) != 1 {
							t.Fatalf("bad agent list %.800s", data)
						}
						agent := list.Result.Agents[0]
						id = agent.OrcaSessionID
						if agent.Kind == "chat" && agent.Title == historyTitle && strings.Contains(agent.LastAssistantMessage, pair[1]) {
							break
						}
						if i == 13 {
							t.Fatalf("missing %s: %.900s", pair[1], data)
						}
						time.Sleep(170 * time.Millisecond)
					}
				}
				var created struct {
					Result struct{ Outcome struct{ Kind string } }
				}
				raw := run("agent", "launch", "--agent", "opencode", "--worktree", "path:"+h.work, "--json")
				if json.Unmarshal([]byte(raw), &created) != nil || created.Result.Outcome.Kind != "structured" {
					t.Fatalf("new chat is not native: %.750s", raw)
				}

			}
			api := newBackend(srv.URL)
			check := func(needle string) nativeChat {
				t.Helper()
				for i := 0; i < 16; i++ {
					links, err := h.links(ctx)
					if err != nil {
						t.Fatal(err)
					}
					if l, ok := links["source"]; ok && l.Idle == 1 {
						var data string
						if kind == "t3" {
							data = run("thread", "show", l.Client, "--messages", "12", "--json")
						} else {
							data = run("agent", "list", "--json")
						}
						if strings.Contains(data, needle) {
							return l
						}
					}
					time.Sleep(220 * time.Millisecond)
				}
				t.Fatal("missing live mirror", needle)
				return nativeChat{}
			}
			syncNow := func() {
				t.Helper()
				if err := h.reconcile(ctx, api, map[string]syncPoint{}); err != nil {
					t.Fatal(err)
				}
			}
			syncNow()
			mirror := check("old-answer")
			changed.Store(true)
			syncNow()
			if updated := check("remote-update"); updated.Client != mirror.Client {
				t.Fatal("duplicate thread")
			}
			syncNow()
			if kind == "t3" {
				if out := run("thread", "send", mirror.Client, "follow-up", "--wait", "--json"); !strings.Contains(out, "new-answer") {
					t.Fatal("could not resume")
				}
			} else {
				run("agent", "send", mirror.Client, "follow-up", "--json")
				check("new-answer")
			}

		})
	}
}

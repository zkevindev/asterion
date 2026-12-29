package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestStreamFiltering(t *testing.T) {
	var out strings.Builder
	for _, raw := range []string{
		`{"type":"skill_analysis_progress","data":{"message":"checking"}}`,
		`{"type":"thread_generating","data":{"id":"t","isGenerating":false,"reason":"reset"}}`,
		`{"type":"thread_generating","data":{"id":"other","isGenerating":false}}`,
		`{"type":"message_delta","data":{"threadId":"other","deltas":[{"type":"text_append","text":"private"}]}}`,
		`{"type":"message_added","data":{"threadId":"t","id":"old","message":{"role":"assistant","parts":[{"type":"text","text":"old"}]}}}`,
		`{"type":"message_added","data":{"threadId":"t","id":"new","message":{"role":"assistant","parts":[{"type":"text","text":"A"}]}}}`,
		`{"type":"message_delta","data":{"threadId":"t","deltas":[{"type":"part_add","part":{"type":"text","text":"B"}},{"type":"text_append","partType":"reasoning","text":"private"},{"type":"text_append","text":"C"}]}}`,
	} {
		var e envelope
		if err := json.Unmarshal([]byte(raw), &e); err != nil {
			t.Fatal(err)
		}
		done, err := e.apply("t", map[string]bool{"old": true}, func(s string) { out.WriteString(s) })
		if err != nil || done {
			t.Fatal(done, err)
		}
	}
	if out.String() != "ABC" {
		t.Fatal(out.String())
	}
}

func TestSessionIsolation(t *testing.T) {
	dir := t.TempDir()
	b := bridge{dir: dir}
	s := session{ID: strings.Repeat("a", 32), Cwd: "/here", Thread: "abc"}
	if err := b.save(&s); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, s.ID+".json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	if b.read("../"+s.ID) != nil || b.read(s.ID).Thread != "abc" {
		t.Fatal("unsafe mapping")
	}
	var out bytes.Buffer
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"session/load","params":{"sessionId":"` + s.ID + `","cwd":"/elsewhere"}}` + "\n")
	if err := b.serve(in, &out); err != nil || !strings.Contains(out.String(), "Unknown session") {
		t.Fatal(out.String(), err)
	}
}

func TestACP(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		name := "complete"
		if cancel {
			name = "cancel"
		}
		t.Run(name, func(t *testing.T) {
			cwd := t.TempDir()
			dir := t.TempDir()
			stopped := make(chan bool, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/settings":
					io.WriteString(w, `{"chat":{"defaultModel":"a:m"}}`)
				case "/api/workspaces":
					json.NewEncoder(w).Encode([]obj{{"id": "w", "path": cwd}})
				case "/api/threads":
					var body struct{ Title string }
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					if want := "Asterion · " + filepath.Base(cwd); body.Title != want {
						t.Errorf("thread title = %q, want %q", body.Title, want)
					}
					io.WriteString(w, `{"id":"t"}`)
				case "/api/threads/t":
					if r.URL.Query().Has("tail") {
						io.WriteString(w, `{"id":"t"}`)
					} else {
						io.WriteString(w, `{"messages":[{"message":{"role":"user","parts":[{"type":"text","text":"hello"}]}},{"message":{"role":"assistant","parts":[{"type":"text","text":"reply"}]}}]}`)
					}
				case "/ws/threads":
					c, err := websocket.Accept(w, r, nil)
					if err != nil {
						t.Error(err)
						return
					}
					defer c.CloseNow()
					ctx, done := context.WithTimeout(r.Context(), 4*time.Second)
					defer done()
					var frame envelope
					if err := wsjson.Read(ctx, c, &frame); err != nil || frame.Type != "generate_response" {
						t.Error("expected prompt", err)
						return
					}
					wsjson.Write(ctx, c, obj{"type": "message_delta", "data": obj{"threadId": "t", "deltas": []obj{{"type": "text_append", "text": "reply"}}}})
					if cancel {
						stopped <- wsjson.Read(ctx, c, &frame) == nil && frame.Type == "stop_generation"
					} else {
						wsjson.Write(ctx, c, obj{"type": "thread_generating", "data": obj{"id": "t", "isGenerating": false}})
					}
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
				}
			}))
			defer srv.Close()
			b := bridge{dir: dir, api: newBackend(srv.URL)}
			in, writer := io.Pipe()
			reader, out := io.Pipe()
			defer writer.Close()
			defer reader.Close()
			go func() { out.CloseWithError(b.serve(in, out)) }()
			enc := json.NewEncoder(writer)
			sc := bufio.NewScanner(reader)
			send := func(method string, params obj) {
				r := obj{"jsonrpc": "2.0", "method": method, "params": params}
				if method != "session/cancel" {
					r["id"] = 1
				}
				if err := enc.Encode(r); err != nil {
					t.Fatal(err)
				}
			}
			read := func(want string) string {
				if !sc.Scan() || !strings.Contains(sc.Text(), want) {
					t.Fatalf("expected %s, got %s (%v)", want, sc.Text(), sc.Err())
				}
				return sc.Text()
			}
			send("initialize", obj{"protocolVersion": 1})
			read("asterion-bridge")
			send("session/new", obj{"cwd": cwd})
			var resp struct{ Result session }
			if err := json.Unmarshal([]byte(read("sessionId")), &resp); err != nil {
				t.Fatal(err)
			}
			id := resp.Result.ID
			if b.read(id) != nil {
				t.Fatal("probe persisted")
			}
			send("session/prompt", obj{"sessionId": id, "prompt": []obj{{"type": "text", "text": "hello"}}})
			read("agent_message_chunk")
			if cancel {
				send("session/cancel", obj{"sessionId": id})
				read("cancelled")
				if !<-stopped {
					t.Fatal("missing stop_generation")
				}
			} else {
				read("end_turn")
			}
			send("session/close", obj{"sessionId": id})
			read("result")
			send("session/load", obj{"sessionId": id, "cwd": cwd})
			read("user_message_chunk")
			read("agent_message_chunk")
			read("result")
		})
	}
}

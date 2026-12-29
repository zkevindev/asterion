package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSharedCatalog(t *testing.T) {
	var stage atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("local command wrote to Alma: %v", r.URL)
			http.Error(w, "", 400)
			return
		}
		switch r.URL.Path {
		case "/api/threads":
			if r.URL.Query().Get("fields") != "list" {
				t.Error("expected catalog")
			}
			a := obj{"id": "source", "title": "Desktop", "isIncognito": stage.Load() >= 2}
			b := obj{"id": "second", "title": "Other"}
			if stage.Load() > 0 {
				a, b = b, a
			}
			json.NewEncoder(w).Encode([]obj{a, b, {"id": "p", "title": "private", "isIncognito": true}, {"id": "c", "title": "private", "parentThreadId": "source"}, {"id": "hidden", "title": "private", "metadata": obj{"gtdStatus": "archived"}}})
		case "/api/threads/source":
			rows := []obj{}
			for i, v := range []struct{ role, text, tool, id string }{{"user", "question", "", "source"}, {"assistant", "private", "tool", "source"}, {"assistant", "private", "", "other"}, {"system", "private", "", "source"}, {"assistant", "reply", "", "source"}} {
				rows = append(rows, obj{"id": string(rune('a' + i)), "threadId": v.id, "parentToolCallId": v.tool, "message": obj{"role": v.role, "parts": []obj{{"type": "text", "text": v.text}, {"type": "reasoning", "text": "private"}}}})
			}
			json.NewEncoder(w).Encode(obj{"id": "source", "title": "Desktop", "messages": rows})
		default:
			t.Errorf("unexpected read %v", r.URL)
			http.Error(w, "", 404)
		}
	}))
	defer srv.Close()
	var output bytes.Buffer
	b := bridge{api: newBackend(srv.URL), history: true, dir: t.TempDir(), out: json.NewEncoder(&output)}
	ctx := context.Background()
	s := &session{ID: strings.Repeat("a", 32), Cwd: "/mobile"}
	check := func(cmd, want string) {
		t.Helper()
		output.Reset()
		if err := b.prompt(ctx, s, cmd); err != nil || !strings.Contains(output.String(), want) || strings.Contains(output.String(), "private") {
			t.Fatal(cmd, err, output.String())
		}
	}
	check("列表", "Desktop")
	stage.Store(1)
	s = b.read(s.ID)
	if s == nil {
		t.Fatal("lost selection on reconnect")
	}
	check("打开 1", "reply")
	if s.Thread != "source" || b.read(s.ID).Thread != "source" {
		t.Fatal("reordered catalog changed selection")
	}
	check("打开 999", "编号")
	check("刷新", "question")
	if s.Thread != "source" {
		t.Fatal("invalid selection changed target")
	}
	output.Reset()
	id := catalogID("/mobile", "source")
	in := strings.NewReader(`{"jsonrpc":"2.0","method":"session/list","id":1,"params":{"cwd":"/mobile"}}` + "\n" + `{"jsonrpc":"2.0","method":"session/load","id":2,"params":{"cwd":"/mobile","sessionId":"` + id + `"}}` + "\n")
	if err := b.serve(in, &output); err != nil || !strings.Contains(output.String(), "agent_message_chunk") || !strings.Contains(output.String(), id) || strings.Contains(output.String(), "private") {
		t.Fatal(err, output.String())
	}
	stage.Store(2)
	for _, cmd := range []string{"刷新", "follow-up"} {
		if err := b.prompt(ctx, s, cmd); !errors.Is(err, unavailable) {
			t.Fatal("revoked conversation", cmd, err)
		}
	}
	check("新对话", "新建对话")
	if b.read(s.ID).Thread != "" {
		t.Fatal("stale binding")
	}
}

func TestHistoryPagingAndUpdates(t *testing.T) {
	var tr thread
	raw := strings.Repeat("文", 13500)
	tr.ID = "a"
	tr.Messages = []row{{ID: "before", Message: message{Role: "user", Parts: []part{{Type: "text", Text: raw}}}}}
	joined := ""
	for off := 0; ; {
		page, next := transcript(tr, off)
		joined = page + joined
		if next == 0 {
			break
		}
		off = next
	}
	if joined != "你 › "+raw+"\n\n" {
		t.Fatal("history truncated")
	}
	tr.Messages = append(tr.Messages, row{ID: "new", Message: message{Role: "assistant", Parts: []part{{Type: "text", Text: "recent"}}}})
	var out strings.Builder
	b := bridge{terminal: func(s string) { out.WriteString(s) }}
	b.catchUp(&session{View: &historyView{Last: "before"}}, tr)
	if !strings.Contains(out.String(), "recent") || strings.Contains(out.String(), "文") {
		t.Fatal("wrong update")
	}
}

func TestTypingInT3(t *testing.T) {
	if mobileInput([]string{"<t3_code_instructions>context</t3_code_instructions>\n<user_request>\n列表\n</user_request>", "<runtime_info>local"}) != "列表" {
		t.Fatal("wrapped request")
	}
	if mobileInput([]string{"说明 <user_request>\n列表\n</user_request>"}) == "列表" {
		t.Fatal("embedded request interpreted")
	}
}

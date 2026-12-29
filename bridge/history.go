package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Match imports against the current catalog and requested working directory.
// An ACP caller cannot supply an Alma thread ID or redirect a native import.
func catalogID(cwd, id string) string {
	h := sha256.Sum256([]byte(cwd + "\x00" + id))
	return fmt.Sprintf("alma-%x", h[:16])
}
func (s *session) imported() bool { return strings.HasPrefix(s.ID, "alma-") }

// Only a displayed page can be selected by number. Persist its IDs with
// the ACP binding so reordering, a reconnect or a restart cannot retarget it.
type historyView struct {
	Mirror bool     `json:"mirror,omitempty"`
	Digest string   `json:"digest,omitempty"`
	IDs    []string `json:"ids,omitempty"`
	Page   int      `json:"page,omitempty"`
	Last   string   `json:"last,omitempty"`
	Offset int      `json:"offset,omitempty"`
}

var unavailable = errors.New("这条 Alma 对话已不可用，请发送「列表」重新选择")

func (t thread) visible() bool {
	return t.ID != "" && t.ID != "." && t.ID != ".." && !strings.ContainsAny(t.ID, "/\\") && !t.IsIncognito && !t.IsHidden && !t.IsArchived && t.ParentThreadID == "" && !t.Metadata.Hidden && !t.Metadata.IsHidden && t.Metadata.GtdStatus != "archived"
}
func (a *backend) catalog(ctx context.Context) ([]thread, error) {
	var all []thread
	if err := a.call(ctx, "threads?fields=list", nil, &all); err != nil {
		return nil, err
	}
	chats := all[:0]
	for _, t := range all {
		if t.visible() {
			chats = append(chats, t)
		}
	}
	sort.SliceStable(chats, func(i, j int) bool { return chats[i].UpdatedAt > chats[j].UpdatedAt })
	return chats, nil
}
func (a *backend) listed(ctx context.Context, id string) error {
	chats, err := a.catalog(ctx)
	if err != nil {
		return err
	}
	for _, t := range chats {
		if t.ID == id {
			return nil
		}
	}
	return unavailable
}
func (t thread) label() string {
	title := []rune(strings.Join(strings.Fields(terminalText(t.Title)), " "))
	if len(title) == 0 {
		return "未命名对话"
	}
	if len(title) > 48 {
		return string(title[:48]) + "…"
	}
	return string(title)
}
func (b *bridge) display(s *session, text string) {
	if b.terminal != nil {
		b.terminal(text)
	} else {
		b.chunk(s.ID, "agent", text)
	}
}

const listSize = 8
const historyEntry = "Alma 会话列表"

func (b *bridge) historyCommand(ctx context.Context, s *session, text string) (bool, error) {
	cmd := strings.TrimSpace(strings.TrimPrefix(text, t3ToolOrigin))
	if strings.HasPrefix(cmd, syncPrefix) {
		return true, b.mirrorTurn(ctx, s, strings.TrimSpace(strings.TrimPrefix(cmd, syncPrefix)))
	}
	if strings.Contains(text, syncPrefix) && (strings.Contains(text, "<t3_code_instructions>") || strings.Contains(text, t3ToolOrigin)) {
		return true, errors.New("无法解析同步标识")
	}
	var view historyView
	if s.View != nil {
		view = *s.View
	}
	next := *s
	next.View = &view
	var out strings.Builder
	switch {
	case cmd == historyEntry || cmd == "列表" || cmd == "会话列表" || cmd == "下一页" || cmd == "上一页" || cmd == "/alma list":
		chats, err := b.api.catalog(ctx)
		if err != nil {
			return true, err
		}
		switch cmd {
		case "下一页":
			view.Page++
		case "上一页":
			view.Page--
		default:
			view.Page = 0
		}
		view.Page = max(0, min(view.Page, (len(chats)-1)/listSize))
		view.IDs = nil
		fmt.Fprintf(&out, "Alma · %d 条对话（第 %d/%d 页）\n", len(chats), view.Page+1, max(1, (len(chats)+listSize-1)/listSize))
		start := view.Page * listSize
		for i, t := range chats[start:min(len(chats), start+listSize)] {
			view.IDs = append(view.IDs, t.ID)
			date := ""
			if at, err := time.Parse(time.RFC3339, t.UpdatedAt); err == nil {
				date = at.Local().Format("01-02 15:04 ")
			}
			if t.ID == s.Thread {
				date += "当前 · "
			}
			fmt.Fprintf(&out, "\n%d. %s%s\n", i+1, date, t.label())
		}
		if len(chats) > 0 {
			out.WriteString("\n发送「打开 1」选择本页对话。")
		}
		if len(chats) > listSize {
			out.WriteString("「上一页」或「下一页」翻页。")
		}
		if s.Thread != "" {
			out.WriteString("「刷新」查看当前对话。")
		} else {
			out.WriteString("直接发消息可新建对话。")
		}
	case cmd == "新对话" || cmd == "/alma new":
		next.Thread = ""
		view = historyView{}
		out.WriteString("下一条消息将在 Alma 新建对话。")
	case cmd == "历史" || cmd == "刷新" || cmd == "更早" || cmd == "/alma refresh" || cmd == "打开" || strings.HasPrefix(cmd, "打开 ") || strings.HasPrefix(cmd, "/alma open "):
		open := strings.HasPrefix(cmd, "打开") || strings.HasPrefix(cmd, "/alma open")
		if open {
			n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(cmd, "打开"), "/alma open")))
			if err != nil || n < 1 || n > len(view.IDs) {
				b.display(s, "请先发送「列表」，再发送「打开 1」等本页编号。")
				return true, nil
			}
			next.Thread = view.IDs[n-1]
		}
		if next.Thread == "" {
			b.display(s, "请先发送「列表」，再发送「打开 1」。")
			return true, nil
		}
		if err := b.api.listed(ctx, next.Thread); err != nil {
			return true, err
		}
		t, err := b.api.thread(ctx, next.Thread, false)
		if err != nil {
			return true, err
		}
		if t.ID != next.Thread || !t.visible() {
			return true, unavailable
		}
		if cmd != "更早" || view.Last != lastTextID(t) {
			view.Offset = 0
		}
		view.Last = lastTextID(t)
		view.Digest = contentKey(t)
		page, offset := transcript(t, view.Offset)
		view.Offset = offset
		fmt.Fprintf(&out, "Alma · %s\n\n%s", t.label(), page)
		if offset > 0 {
			out.WriteString("\n「更早」查看上一段。")
		}
		out.WriteString("\n直接回复可续聊。「刷新」看最新消息，「列表」切换对话，「新对话」另开。")
	case strings.Contains(text, historyEntry) && (strings.Contains(text, "<t3_code_instructions>") || strings.Contains(text, t3ToolOrigin)):
		return true, errors.New("无法识别 T3 控制消息，请输入「列表」")
	case cmd == "/alma" || strings.HasPrefix(cmd, "/alma "):
		b.display(s, "列表 · 打开 1 · 刷新 · 更早 · 新对话")
		return true, nil
	default:
		return false, nil
	}
	if (s.imported() || (s.View != nil && s.View.Mirror)) && s.Thread != next.Thread {
		b.display(s, "导入的会话固定关联原对话，请在新的 Asterion 聊天中发送「列表」切换。")
		return true, nil
	}
	if b.terminal == nil {
		if err := b.save(&next); err != nil {
			return true, err
		}
	}
	*s = next
	b.display(s, out.String())
	return true, nil
}
func chatText(id string, r row) string {
	if r.ParentToolCallID != "" || (r.ThreadID != "" && r.ThreadID != id) || (r.Message.Role != "user" && r.Message.Role != "assistant") {
		return ""
	}
	return strings.TrimSpace(terminalText(r.Message.text()))
}
func lastTextID(t thread) string {
	for i := len(t.Messages) - 1; i >= 0; i-- {
		if chatText(t.ID, t.Messages[i]) != "" {
			return t.Messages[i].ID
		}
	}
	return ""
}
func transcript(t thread, offset int) (string, int) {
	var out strings.Builder
	for _, r := range t.Messages {
		text := chatText(t.ID, r)
		if text == "" {
			continue
		}
		role := "Alma"
		if r.Message.Role == "user" {
			role = "你"
		}
		fmt.Fprintf(&out, "%s › %s\n\n", role, text)
	}
	data := []rune(out.String())
	if len(data) == 0 {
		return "暂无可显示的文本。", 0
	}
	end := len(data) - offset
	if end <= 0 {
		end = len(data)
	}
	start := max(0, end-6000)
	next := 0
	if start > 0 {
		next = len(data) - start
	}
	return string(data[start:end]), next
}

// Show cross-client changes as local output only. Never prepend history
// to the user's prompt: Alma already owns the full conversation.
func (b *bridge) catchUp(s *session, t thread) {
	if lastTextID(t) == s.View.Last {
		return
	}
	for i, r := range t.Messages {
		if r.ID == s.View.Last {
			t.Messages = t.Messages[i+1:]
			page, _ := transcript(t, 0)
			b.display(s, "Alma · 其他端更新\n\n"+page+"当前回复\n\n")
			return
		}
	}
	b.display(s, "Alma 对话已更新，发送「刷新」查看最新记录。\n\n")
}

// The pinned T3 adapter wraps typed text in a user_request block and
// appends a second, T3-only runtime block. Never search arbitrary user prose
// for commands, or store these wrappers as part of Alma's shared transcript.
func mobileInput(parts []string) string {
	if len(parts) > 0 && len(parts) <= 2 && (len(parts) == 1 || strings.HasPrefix(parts[1], "<runtime_info>")) {
		raw := parts[0]
		if strings.HasPrefix(raw, "<t3_code_instructions>") || strings.HasPrefix(raw, "<user_request>") {
			_, tail, ok := strings.Cut(raw, "<user_request>\n")
			if body, closed := strings.CutSuffix(tail, "\n</user_request>"); ok && closed {
				return body
			}
		}
	}
	return strings.Join(parts, "\n")
}

const t3ToolOrigin = "[T3 Code: this message came through T3 Code's tools, not from the user typing in this chat.]\n\n"

package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
)

const syncPrefix = "Alma · 同步 "

// The ref appears in a client's ordinary chat transcript. It is neither
// a credential nor a raw thread ID. Revalidate against the catalog every time.
func (a *backend) reference(id string) string {
	sum := sha256.Sum256([]byte(a.base + "\x00" + id))
	return fmt.Sprintf("%x", sum[:8])
}

func contentKey(t thread) string {
	for i := len(t.Messages) - 1; i >= 0; i-- {
		if text := chatText(t.ID, t.Messages[i]); text != "" {
			sum := sha256.Sum256([]byte(text))
			return fmt.Sprintf("%x", sum[:12])
		}
	}
	return ""
}

func (v *historyView) remember(t thread) {
	v.Last = lastTextID(t)
	v.Digest = contentKey(t)
	v.Offset = 0
}
func (v *historyView) matches(t thread) bool {
	return v != nil && v.Last == lastTextID(t) && (v.Digest == "" || v.Digest == contentKey(t))
}

// A background turn is consumed locally, including when parsing, visibility
// checks or binding fail. It must never create a thread or reach a model.
func (b *bridge) mirrorTurn(ctx context.Context, s *session, ref string) error {
	chats, err := b.api.catalog(ctx)
	if err != nil {
		return err
	}
	id := ""
	for _, c := range chats {
		if b.api.reference(c.ID) == ref {
			if id != "" {
				return unavailable
			}
			id = c.ID
		}
	}
	if id == "" || (s.Thread != "" && s.Thread != id) {
		return unavailable
	}
	t, err := b.api.thread(ctx, id, false)
	if err != nil {
		return err
	}
	if t.ID != id || !t.visible() {
		return unavailable
	}
	if t.IsGenerating {
		return errors.New("Alma 正在回复，稍后再同步")
	}
	v := historyView{Mirror: true}
	if s.View != nil {
		v = *s.View
	}
	if s.Thread != "" && v.matches(t) {
		b.display(s, "已同步")
		return nil
	}
	// Keep a native thread permanently bound once selected by the worker.
	v.Mirror = true
	delta := t
	if v.Last != "" {
		for i, r := range t.Messages {
			if r.ID == v.Last && i+1 < len(t.Messages) {
				delta.Messages = t.Messages[i+1:]
				break
			}
		}
	}
	v.remember(t)
	page, offset := transcript(delta, 0)
	v.Offset = offset
	next := *s
	next.View = &v
	next.Thread = id
	if err := b.save(&next); err != nil {
		return err
	}
	*s = next
	if offset > 0 {
		page += "\n发送「更早」查看前面的内容。"
	}
	b.display(s, strings.TrimSpace(page))
	return nil
}

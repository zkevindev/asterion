//go:build darwin

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const instance = "acpRegistry_asterion"

func (h mobileHost) configureT3() error {
	dir := filepath.Join(h.home, "data", "userdata")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file := filepath.Join(dir, "settings.json")
	cfg := obj{}
	if raw, err := os.ReadFile(file); err == nil {
		if json.Unmarshal(raw, &cfg) != nil || cfg == nil {
			return errors.New("T3 配置文件不可读，已保留原文件")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	cfg["defaultModelSelection"] = obj{"instanceId": instance, "model": "asterion"}
	providers, _ := cfg["providerInstances"].(obj)
	if providers == nil {
		providers = obj{}
		cfg["providerInstances"] = providers
	}
	providers[instance] = obj{"driver": "acpRegistry", "displayName": "Asterion", "enabled": true, "config": obj{"source": "local", "commandPath": h.exe, "commandArgs": []string{"--port", h.portArg(), "--alma-history"}}}
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if err = os.WriteFile(file+".new", data, 0600); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}

func shellArg(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

type orcaWorktree struct {
	ID, RepoID, HostID, Path   string
	IsMainWorktree, IsArchived bool
}

// Mobile-created workspaces can share the folder's path. Never select one
// by cwd, or close a pane in a workspace created by the phone.
func mainWorktree(trees []orcaWorktree, repoID, path string) (string, error) {
	var selector string
	for _, tree := range trees {
		if tree.RepoID != repoID || repoID == "" || tree.Path != path || tree.HostID != "local" || !tree.IsMainWorktree || tree.IsArchived || tree.ID == "" {
			continue
		}
		if selector != "" {
			return "", errors.New("Orca 主工作区不唯一")
		}
		selector = "id:" + tree.ID
	}
	if selector == "" {
		return "", errors.New("找不到 Orca 主工作区")
	}
	return selector, nil
}

func (h *mobileHost) prepareOrca(ctx context.Context) error {
	var repo struct {
		OK     bool
		Result struct{ Repo struct{ ID, Path string } }
	}
	if h.query(ctx, &repo, "repo", "add", "--kind", "folder", "--path", h.work, "--json") != nil || !repo.OK || repo.Result.Repo.Path != h.work {
		return errors.New("无法初始化 Orca 工作区")
	}
	var trees struct {
		OK     bool
		Result struct{ Worktrees []orcaWorktree }
	}
	if h.query(ctx, &trees, "worktree", "list", "--json") != nil || !trees.OK {
		return errors.New("无法读取 Orca 工作区")
	}
	selector, err := mainWorktree(trees.Result.Worktrees, repo.Result.Repo.ID, h.work)
	if err != nil {
		return err
	}
	// Orca keeps the tab record even when the managed PTY has exited.
	// Only retire this adapter's previous, non-writable pane.
	marker := filepath.Join(h.home, "chat-pane")
	if previous, err := os.ReadFile(marker); err == nil && len(previous) > 0 {
		var list struct {
			Result struct {
				Terminals []struct {
					Handle, LeafID, TabID, Title string
					Writable                     bool
				}
			}
		}
		if h.query(ctx, &list, "terminal", "list", "--worktree", selector, "--json") == nil {
			for _, old := range list.Result.Terminals {
				if old.TabID+":"+old.LeafID == string(previous) && !old.Writable && old.Title == "Asterion" && old.Handle != "" {
					_ = h.command(ctx, "terminal", "close", "--terminal", old.Handle, "--json").Run()
				}
			}
		}
	}
	if err := h.configureOrcaChat(ctx); err != nil {
		return err
	}
	h.selector = selector
	return h.openOrcaHistory(ctx, selector)
}

type orcaOffer struct {
	OK     bool
	Result struct {
		Available                                   bool
		Scope, ConnectionMode, Endpoint, PairingURL string
	}
}

func (o orcaOffer) valid(address string) bool {
	r := o.Result
	if !o.OK || !r.Available || r.Scope != "mobile" || r.ConnectionMode != "local-only" || r.Endpoint != "ws://"+address {
		return false
	}
	u, err := url.Parse(r.PairingURL)
	if err != nil || u.Scheme != "orca" || u.Host != "pair" || u.User != nil || u.Path != "" || u.Fragment != "" || len(u.Query()) != 1 || len(u.Query()["code"]) != 1 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(u.Query().Get("code"), "="))
	var v struct{ Endpoint, Scope, DeviceToken, PublicKeyB64 string }
	return err == nil && json.Unmarshal(raw, &v) == nil && v.Endpoint == r.Endpoint && v.Scope == "mobile" && v.DeviceToken != "" && v.PublicKeyB64 != ""
}

type t3Offer struct {
	ID, PairURL string
	Scopes      []string
	ExpiresAt   time.Time
}

func (o t3Offer) valid(address string) bool {
	u, err := url.Parse(o.PairURL)
	if err != nil || u.Scheme != "http" || u.Host != address || u.User != nil || u.Path != "/pair" || u.RawQuery != "" {
		return false
	}
	f, err := url.ParseQuery(u.Fragment)
	return err == nil && len(f) == 1 && len(f["token"]) == 1 && f.Get("token") != "" && len(o.Scopes) == 2 && o.Scopes[0] == "orchestration:read" && o.Scopes[1] == "orchestration:operate" && time.Until(o.ExpiresAt) > 0 && time.Until(o.ExpiresAt) <= 6*time.Minute
}
func (h mobileHost) pair(ctx context.Context) (pairingOffer, error) {
	event := pairingOffer{Until: time.Now().Add(5 * time.Minute)}
	if h.kind == "orca" {
		var o orcaOffer
		if h.query(ctx, &o, "pair", "--mobile", "--address", h.ip, "--rotate", "--json") != nil || !o.valid(h.address) {
			return event, errors.New("未获得仅限局域网的 Orca 手机配对码")
		}
		event.Link = o.Result.PairingURL
		return event, nil
	}
	const label = "Asterion Mobile"
	var pending []struct{ ID, Label string }
	if err := h.query(ctx, &pending, "auth", "pairing", "list", "--json"); err != nil {
		return event, err
	}
	for _, old := range pending {
		if old.Label == label {
			if err := h.command(ctx, "auth", "pairing", "revoke", old.ID).Run(); err != nil {
				return event, fmt.Errorf("旧的 T3 配对码撤销失败")
			}
		}
	}
	var o t3Offer
	if h.query(ctx, &o, "auth", "pairing", "create", "--ttl", "5m", "--label", label, "--scope", "orchestration:read", "--scope", "orchestration:operate", "--base-url", "http://"+h.address, "--json") != nil || !o.valid(h.address) {
		return event, errors.New("未获得限于对话权限的 T3 配对码")
	}
	event.Link = o.PairURL
	event.Until = o.ExpiresAt
	return event, nil
}

// Seed a discoverable local-only entry once. Never inject control turns into
// an existing user conversation. The picker also works in any Asterion chat.
func (h mobileHost) prepareHistory(ctx context.Context) {
	marker := filepath.Join(h.home, "alma-history-"+h.portArg())
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		return
	}
	ctx, done := context.WithTimeout(ctx, 15*time.Second)
	defer done()
	var threads []struct{ Title, ProviderInstanceID string }
	if h.query(ctx, &threads, "thread", "list", "--project", ".", "--json") != nil {
		return
	}
	const title = historyTitle
	for _, th := range threads {
		if th.Title == title && th.ProviderInstanceID == instance {
			return
		}
	}
	for _, model := range []string{"default", "asterion"} {
		out, err := h.command(ctx, "thread", "start", "--provider", instance, "--model", model, "--title", title, "--json", "--wait", ".", historyEntry).CombinedOutput()
		if err == nil {
			_ = os.WriteFile(marker, []byte("1"), 0600)
			return
		}
		if !strings.Contains(string(out), "not advertised by provider") {
			return
		}
	}
}

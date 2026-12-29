package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The CLI has no settings subcommand. Use the managed instance's local
// settings API, never the desktop profile or a phone-facing transport.
func (h mobileHost) orcaSetting(ctx context.Context, method string, params obj, result any) error {
	var runtime struct {
		AuthToken  string
		Transports []struct{ Kind, Endpoint string }
	}
	raw, err := os.ReadFile(filepath.Join(h.home, "data", "orca-runtime.json"))
	if err != nil || json.Unmarshal(raw, &runtime) != nil || runtime.AuthToken == "" {
		return errors.New("Orca 本地配置通道未就绪")
	}
	for _, tr := range runtime.Transports {
		if tr.Kind != "unix" || !filepath.IsAbs(tr.Endpoint) {
			continue
		}
		conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", tr.Endpoint)
		if err != nil {
			return errors.New("无法连接 Orca 本地配置通道")
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(4 * time.Second))
		if err = json.NewEncoder(conn).Encode(obj{"method": method, "params": params, "id": "bridge-settings", "authToken": runtime.AuthToken}); err != nil {
			return errors.New("无法请求 Orca 设置")
		}
		var reply struct {
			OK     bool
			Result json.RawMessage
			Error  struct{ Code string }
		}
		if json.NewDecoder(io.LimitReader(conn, 4<<20)).Decode(&reply) != nil || !reply.OK {
			return fmt.Errorf("Orca 设置请求失败 %s %s", method, reply.Error.Code)
		}
		if result != nil {
			return json.Unmarshal(reply.Result, result)
		}
		return nil
	}
	return errors.New("Orca 本地配置通道不可用")
}

// Orca exposes a fixed agent list. The OpenCode slot speaks standard ACP.
// Configure only our dedicated orcad instance and check the effective
// command before submitting even a local navigation command.
func (h mobileHost) configureOrcaChat(ctx context.Context) error {
	var cfg struct {
		Settings struct {
			DefaultTuiAgent, AgentDefaultSurface string
			AgentCmdOverrides                    map[string]string
		}
	}
	command := shellArg(h.exe) + " --port " + h.portArg() + " --alma-history"
	if err := h.orcaSetting(ctx, "settings.get", obj{}, &cfg); err != nil {
		return err
	}
	current := cfg.Settings.AgentCmdOverrides["opencode"]
	if current != "" && current != command && !(strings.HasPrefix(current, shellArg(h.exe)+" --port ") && strings.HasSuffix(current, " --alma-history")) {
		return errors.New("Orca 专用配置已有自定义 OpenCode 命令，请检查后重试")
	}
	if current != command {
		if err := h.orcaSetting(ctx, "settings.mutateAgentLaunch", obj{"type": "command", "agent": "opencode", "value": command}, nil); err != nil {
			return err
		}
	}
	if cfg.Settings.DefaultTuiAgent != "opencode" || cfg.Settings.AgentDefaultSurface != "chat" {
		if err := h.orcaSetting(ctx, "settings.update", obj{"defaultTuiAgent": "opencode", "agentDefaultSurface": "chat"}, nil); err != nil {
			return err
		}
	}
	cfg.Settings.AgentCmdOverrides = nil
	if err := h.orcaSetting(ctx, "settings.get", obj{}, &cfg); err != nil {
		return err
	}
	if cfg.Settings.AgentCmdOverrides["opencode"] != command || cfg.Settings.DefaultTuiAgent != "opencode" || cfg.Settings.AgentDefaultSurface != "chat" {
		return errors.New("Orca 聊天配置未生效")
	}
	return nil
}

const historyTitle = "Alma · 历史对话"

func (h mobileHost) openOrcaHistory(ctx context.Context, selector string) error {
	marker := filepath.Join(h.home, "alma-history-"+h.portArg())
	old, _ := os.ReadFile(marker)
	var list struct {
		Result struct {
			Agents []struct{ OrcaSessionID, Agent, Kind, WorktreeID, Title string }
		}
	}
	if err := h.query(ctx, &list, "agent", "list", "--json"); err != nil {
		return err
	}
	for _, v := range list.Result.Agents {
		if v.Kind == "chat" && v.Agent == "opencode" && "id:"+v.WorktreeID == selector && (v.OrcaSessionID == string(old) || v.Title == historyTitle) {
			return nil
		}
	}
	var result struct {
		OK     bool
		Result struct {
			Outcome struct{ Kind, SessionID string }
		}
	}
	err := h.query(ctx, &result, "agent", "launch", "--agent", "opencode", "--surface", "chat", "--worktree", selector, "--prompt", historyEntry, "--focus", "--json")
	id := result.Result.Outcome.SessionID
	if err != nil || !result.OK || result.Result.Outcome.Kind != "structured" || id == "" {
		return errors.New("Orca 未能开启原生聊天，请检查运行组件")
	}
	if err := os.WriteFile(marker, []byte(id), 0600); err != nil {
		return err
	}
	return h.command(ctx, "chat", "rename", "--session", id, "--name", historyTitle, "--json").Run()
}

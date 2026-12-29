package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Only aggregate counts and timestamps may leave the supervisor. A phone can
// pair several times, and an established socket isn't proof of authentication.
type presence struct {
	Records     *int  `json:"records"`
	LastSeen    int64 `json:"lastSeen"`
	Connections *int  `json:"connections"`
}

func (h mobileHost) presence(ctx context.Context, pid int) presence {
	var p presence
	if h.kind == "t3" {
		var sessions []struct {
			Scopes                     []string
			LastConnectedAt, ExpiresAt time.Time
		}
		if h.query(ctx, &sessions, "auth", "session", "list", "--json") == nil {
			n := 0
			for _, s := range sessions {
				if !s.ExpiresAt.IsZero() && time.Now().After(s.ExpiresAt) {
					continue
				}
				if len(s.Scopes) != 2 || s.Scopes[0] != "orchestration:read" || s.Scopes[1] != "orchestration:operate" {
					continue
				}
				n++
				p.LastSeen = max(p.LastSeen, s.LastConnectedAt.UnixMilli())
			}
			p.Records = &n
		}
	} else {
		if data, err := os.ReadFile(filepath.Join(h.home, "data", "orca-devices.json")); err == nil {
			p = orcaPresence(data)
		} else if os.IsNotExist(err) {
			p.Records = new(int)
		}
	}
	_, port, _ := net.SplitHostPort(h.address)
	out, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-a", "-p", strconv.Itoa(pid), "-iTCP:"+port, "-FT").Output()
	if err == nil && strings.Contains(string(out), "TST=LISTEN") {
		n := strings.Count(string(out), "TST=ESTABLISHED")
		p.Connections = &n
	}
	return p
}
func orcaPresence(data []byte) presence {
	var devices []struct {
		Scope, CallerFingerprint string
		LastSeenAt, RevokedAt    int64
	}
	if json.Unmarshal(data, &devices) != nil {
		return presence{}
	}
	keys := map[string]bool{}
	p := presence{}
	for _, d := range devices {
		if d.Scope != "mobile" || d.CallerFingerprint == "" || d.LastSeenAt <= 0 || d.RevokedAt != 0 {
			continue
		}
		keys[d.CallerFingerprint] = true
		p.LastSeen = max(p.LastSeen, d.LastSeenAt)
	}
	n := len(keys)
	p.Records = &n
	return p
}

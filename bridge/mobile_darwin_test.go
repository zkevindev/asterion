package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestT3RejectsUnexpectedGrants(t *testing.T) {
	const host = "192.168.1.2:24241"
	o := t3Offer{PairURL: "http://" + host + "/pair#token=test", Scopes: []string{"orchestration:read", "orchestration:operate"}, ExpiresAt: time.Now().Add(time.Minute)}
	if !o.valid(host) || o.valid("192.168.1.2:23461") {
		t.Fatal("wrong destination")
	}
	o.Scopes = append(o.Scopes, "terminal:operate")
	if o.valid(host) {
		t.Fatal("broad access")
	}
	o.Scopes = o.Scopes[:2]
	o.ExpiresAt = time.Now().Add(-time.Minute)
	if o.valid(host) {
		t.Fatal("expired")
	}
}
func TestOrcaLocalOnly(t *testing.T) {
	const host = "192.168.1.2:24242"
	o := orcaOffer{OK: true}
	r := &o.Result
	r.Available = true
	r.Scope = "mobile"
	r.Endpoint = "ws://" + host
	r.ConnectionMode = "local-only"
	encode := func(addr string) string {
		b, _ := json.Marshal(obj{"scope": "mobile", "endpoint": addr, "deviceToken": "sample", "publicKeyB64": "sample"})
		return "orca://pair?code=" + base64.RawURLEncoding.EncodeToString(b)
	}
	r.PairingURL = encode(r.Endpoint)
	if !o.valid(host) {
		t.Fatal("rejected valid offer")
	}
	r.ConnectionMode = "relay"
	if o.valid(host) {
		t.Fatal("accepted relay")
	}
	r.ConnectionMode = "local-only"
	r.PairingURL = encode("ws://other")
	if o.valid(host) {
		t.Fatal("accepted wrong embedded endpoint")
	}
}
func TestMobileSettings(t *testing.T) {
	h := mobileHost{home: t.TempDir(), exe: "/Applications/Asterion.app/Contents/Resources/Bridge/asterion-bridge", port: 23461}
	if err := h.configureT3(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(h.home, "data/userdata/settings.json")
	data, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(data), h.exe) {
		t.Fatal("missing provider")
	}
	if err = os.WriteFile(file, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if h.configureT3() == nil {
		t.Fatal("overwrote unreadable settings")
	}
}
func TestTerminalText(t *testing.T) {
	if got := terminalText("\x1b]52;test\x07\u009b\r中文\n"); got != "]52;test中文\n" {
		t.Fatalf("%q", got)
	}
}

func TestPluginControlPipe(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	if !controlPipe(read) || !controlPipe(write) {
		t.Fatal("pipe rejected")
	}
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, fd := range pair {
		f := os.NewFile(uintptr(fd), "child-stdio")
		defer f.Close()
		if !controlPipe(f) {
			t.Fatal("Node socketpair rejected")
		}
	}
	f, err := os.CreateTemp(t.TempDir(), "file")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if controlPipe(f) {
		t.Fatal("file accepted")
	}
}

func TestPanelEventNeverContainsCredential(t *testing.T) {
	data, err := json.Marshal(mobileEvent{Address: "192.168.1.3:24241"})
	if err != nil || strings.Contains(string(data), "Link") {
		t.Fatal("unexpected credential field")
	}
}

func TestOrcaMobileWorkspaceSharesPath(t *testing.T) {
	main := orcaWorktree{ID: "original", RepoID: "repo", Path: "/Asterion", HostID: "local", IsMainWorktree: true}
	mobile := main
	mobile.ID = "mobile"
	mobile.IsMainWorktree = false
	if got, err := mainWorktree([]orcaWorktree{mobile, main}, "repo", main.Path); err != nil || got != "id:original" {
		t.Fatal(got, err)
	}
	for _, trees := range [][]orcaWorktree{{mobile}, {main, main}} {
		if _, err := mainWorktree(trees, "repo", main.Path); err == nil {
			t.Fatal("unsafe workspace selection")
		}
	}
}

func TestOrcaRecords(t *testing.T) {
	p := orcaPresence([]byte(`[{"scope":"mobile","callerFingerprint":"a","lastSeenAt":1},{"scope":"mobile","callerFingerprint":"a","lastSeenAt":2},{"scope":"mobile","lastSeenAt":4},{"scope":"desktop","callerFingerprint":"b","lastSeenAt":5}]`))
	if p.Records == nil || *p.Records != 1 || p.LastSeen != 2 {
		t.Fatal(p)
	}
	if orcaPresence([]byte("invalid")).Records != nil {
		t.Fatal("invalid data reported as zero")
	}
}

package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func silent(string, int) {}

func TestPinnedAsset(t *testing.T) {
	a := asset{name: "test", size: 3, sha: fmt.Sprintf("%x", sha256.Sum256([]byte("abc")))}
	for _, data := range []string{"ab", "abcd", "abd", "abc"} {
		dst := filepath.Join(t.TempDir(), "archive")
		err := a.save(context.Background(), strings.NewReader(data), dst, silent)
		if (err == nil) != (data == "abc") {
			t.Fatalf("unexpected validation for %q: %v", data, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.save(ctx, strings.NewReader("abc"), filepath.Join(t.TempDir(), "archive"), silent); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestInstallRollbackAndReuse(t *testing.T) {
	base := t.TempDir()
	dir := componentPath(base, "t3")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(dir, "prior")
	if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	fail := func(a asset, ctx context.Context, file string, p progress) error {
		calls++
		if a.name != "T3 Code" {
			t.Fatal(a.name)
		}
		return badDigest
	}
	if _, err := install(context.Background(), "t3", base, "", fail, silent); !errors.Is(err, badDigest) {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(base)
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "keep" || len(entries) != 1 {
		t.Fatal("damaged prior version or leaked staging files")
	}
	if err := os.WriteFile(filepath.Join(dir, "t3"), []byte("test"), 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := install(context.Background(), "t3", base, "", fail, silent); got != dir || err != nil || calls != 1 {
		t.Fatal("cache miss", got, err, calls)
	}
}

// Run explicitly with a directory of original release archives. The same
// size and digest checks apply to these fixtures as to a network download.
func TestOfficialArchives(t *testing.T) {
	src := os.Getenv("BRIDGE_TEST_ARCHIVES")
	if src == "" && os.Getenv("BRIDGE_TEST_DOWNLOAD") != "1" {
		t.Skip("no official archives supplied")
	}
	base := t.TempDir()
	tools, _ := filepath.Abs("mac")
	for _, kind := range []string{"t3", "orca"} {
		t.Run(kind, func(t *testing.T) {
			fetch := func(a asset, ctx context.Context, dst string, p progress) error {
				if src == "" {
					return a.download(ctx, dst, p)
				}
				file, err := os.Open(filepath.Join(src, filepath.Base(a.url)))
				if err != nil {
					return err
				}
				defer file.Close()
				return a.save(ctx, file, dst, p)
			}
			dir, err := install(context.Background(), kind, base, tools, fetch, silent)
			if err != nil {
				t.Fatal(err)
			}
			h := mobileHost{kind: kind, component: dir, home: t.TempDir(), work: t.TempDir()}
			if exe := os.Getenv("BRIDGE_TEST_EXE"); exe != "" {
				h.exe = exe
				smokeService(t, h)
			}
			if data, err := h.command(context.Background(), "--version").CombinedOutput(); err != nil {
				t.Fatalf("%v: %.250s", err, data)
			}
		})
	}
}

// Exercise the installed binaries without the user's profiles, an external
// listener, any pairing tokens, or a model call.
func smokeService(t *testing.T, h mobileHost) {
	t.Helper()
	home, err := os.MkdirTemp("/private/tmp", "br-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	h.home = home
	h.work = filepath.Join(home, "Asterion")
	if err = os.Mkdir(h.work, 0700); err != nil {
		t.Fatal(err)
	}
	h.port = 23461
	h.ip = "127.0.0.1"
	l, err := net.Listen("tcp4", h.ip+":0")
	if err != nil {
		t.Fatal(err)
	}
	h.address = l.Addr().String()
	l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if h.kind == "t3" {
		if err = h.configureT3(); err != nil {
			t.Fatal(err)
		}
	}
	cmd := h.server(ctx)
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	for {
		if ctx.Err() != nil {
			t.Fatal("local service did not listen")
		}
		conn, err := net.DialTimeout("tcp4", h.address, time.Second)
		if err == nil {
			conn.Close()
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err = h.prepare(ctx); err != nil {
		t.Fatal(err)
	}
}

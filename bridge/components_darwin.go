package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

// Archives stay out of the distributable. Only these exact releases may be
// unpacked. Changing a digest also changes the installation directory.
type asset struct {
	name, url, sha string
	size           int64
}

var components = map[string][]asset{
	"t3": {
		{"T3 Code", "https://github.com/pingdotgg/t3code/releases/download/v0.1.18/t3-0.1.18-darwin-arm64.tar.gz", "87f84d2fcce6ddc3bada3373bb32fac216892310a6b7e8891f6f2cbe4090f26d", 163611226},
	},
	"orca": {
		{"Node.js", "https://nodejs.org/dist/v26.13.1/node-v26.13.1-darwin-arm64.tar.gz", "aec2514ea1ceb2ba52455e9ec65986f6749a06dd759e5db2a72e6889668c9735", 58340590},
		{"Orca", "https://github.com/stablyai/orca/releases/download/v1.4.326/Orca-1.4.326-arm64-mac.zip", "2357830e6a9efbd0e3fe669d9d707f42fdf179d5d90ff2f17fd79b559d46dc83", 348196889},
	},
}
var client = http.Client{Timeout: 30 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
	if len(via) > 5 || r.URL.Scheme != "https" {
		return errors.New("unsafe redirect")
	}
	return nil
}}

type progress func(string, int)

func (a asset) download(ctx context.Context, file string, report progress) error {
	req, err := http.NewRequestWithContext(ctx, "GET", a.url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download status %d", resp.StatusCode)
	}
	return a.save(ctx, resp.Body, file, report)
}

var badDigest = errors.New("组件校验失败，已取消安装")

func (a asset) save(ctx context.Context, r io.Reader, file string, report progress) error {
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	var n int64
	for n < a.size && err == nil {
		if err = ctx.Err(); err != nil {
			break
		}
		var count int64
		count, err = io.CopyN(io.MultiWriter(f, hash), r, min(2<<20, a.size-n))
		n += count
		report(a.name, int(n*100/a.size))
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if extra, e := io.CopyN(io.Discard, r, 1); extra != 0 || e != io.EOF || fmt.Sprintf("%x", hash.Sum(nil)) != a.sha {
		return badDigest
	}
	return nil
}

// macOS ships bsdtar, which supports both ZIP and gzip. Only unpack after
// the entire archive has matched the pinned length and SHA-256.
func unpack(ctx context.Context, kind, archive, stage string) error {
	extract := func(strip string, paths ...string) error {
		args := []string{"-xf", archive, "-C", stage, "--no-same-owner", "--strip-components", strip}
		return exec.CommandContext(ctx, "/usr/bin/tar", append(args, paths...)...).Run()
	}
	switch kind {
	case "T3 Code":
		return extract("1")
	case "Node.js":
		return extract("1", "node-v26.13.1-darwin-arm64/bin/node", "node-v26.13.1-darwin-arm64/LICENSE")
	case "Orca":
		const r = "Orca.app/Contents/Resources/"
		if err := extract("4", r+"orcad-template"); err != nil {
			return err
		}
		if err := extract("4", r+"app.asar.unpacked/out/mobile-web"); err != nil {
			return err
		}
		const pty = r + "node_modules/node-pty/"
		if err := extract("3", pty+"lib", pty+"package.json", pty+"LICENSE"); err != nil {
			return err
		}
		for _, sub := range []string{"bin", "node_modules"} {
			if err := exec.CommandContext(ctx, "/usr/bin/ditto", filepath.Join(stage, "targets/darwin-arm64", sub), filepath.Join(stage, sub)).Run(); err != nil {
				return err
			}
		}
		for _, path := range []string{"bin/orca-provider-exec", "node_modules/node-pty/build/Release/spawn-helper", "node_modules/node-pty/build/Release/journal-file-lock"} {
			if err := os.Chmod(filepath.Join(stage, path), 0700); err != nil {
				return err
			}
		}
		return nil
	}
	return errors.New("unknown component")
}

func componentPath(base, kind string) string {
	key := "layout1"
	for _, a := range components[kind] {
		key += a.sha
	}
	return filepath.Join(base, fmt.Sprintf("%s-%x", kind, sha256.Sum256([]byte(key))))
}

func ready(dir, kind string) bool {
	paths := []string{"t3"}
	if kind == "orca" {
		paths = []string{"bin/node", "orcad-server.js", "out/cli/index.js", "out/mobile-web/manifest.json", "node_modules/node-pty/build/Release/spawn-helper"}
	}
	for _, path := range paths {
		info, err := os.Lstat(filepath.Join(dir, path))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return false
		}
		if (path == "t3" || path == "bin/node") && info.Mode()&0100 == 0 {
			return false
		}
	}
	return true
}

type fetchAsset func(asset, context.Context, string, progress) error

// Called under mobile/<kind>/bridge.lock. A failed upgrade leaves all prior
// versions and every pairing profile alone. The final rename commits the install.
func install(ctx context.Context, kind, base, tools string, fetch fetchAsset, report progress) (string, error) {
	if runtime.GOARCH != "arm64" || len(components[kind]) == 0 {
		return "", errors.New("仅支持 Apple Silicon Mac")
	}
	dest := componentPath(base, kind)
	if ready(dest, kind) {
		return dest, nil
	}
	if err := os.MkdirAll(base, 0700); err != nil {
		return "", err
	}
	work, err := os.MkdirTemp(base, "."+kind+"-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	stage := filepath.Join(work, "installed")
	if err = os.Mkdir(stage, 0700); err != nil {
		return "", err
	}
	for _, a := range components[kind] {
		report(a.name, 0)
		archive := filepath.Join(work, "download")
		if err = fetch(a, ctx, archive, report); err != nil {
			if errors.Is(err, badDigest) {
				return "", badDigest
			}
			return "", fmt.Errorf("%s 下载失败，请检查网络和磁盘空间后重试", a.name)
		}
		report(a.name, -1)
		if err = unpack(ctx, a.name, archive, stage); err != nil {
			return "", fmt.Errorf("%s 解压失败，请检查磁盘空间", a.name)
		}
		if err = os.Remove(archive); err != nil {
			return "", err
		}
	}
	if !ready(stage, kind) {
		return "", errors.New("运行组件不完整")
	}
	if kind == "orca" {
		node := filepath.Join(stage, "bin/node")
		for _, args := range [][]string{{filepath.Join(tools, "check_mobile.mjs"), filepath.Join(stage, "out")}, {"-e", "require('node-pty')"}} {
			cmd := exec.CommandContext(ctx, node, args...)
			cmd.Dir = stage
			if err = cmd.Run(); err != nil {
				return "", errors.New("Orca 手机资源或终端验证失败")
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = os.Rename(dest, filepath.Join(work, "incomplete")); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err = os.Rename(stage, dest); err != nil {
		return "", err
	}
	return dest, nil
}

func (h *mobileHost) ensureComponents(ctx context.Context, enc *json.Encoder) error {
	base := filepath.Join(filepath.Dir(filepath.Dir(h.home)), "components")
	dir, err := install(ctx, h.kind, base, h.root, asset.download, func(name string, percent int) {
		_ = enc.Encode(mobileEvent{Component: name, Percent: percent})
	})
	if err == nil {
		h.component = dir
		_ = enc.Encode(mobileEvent{Component: "ready"})
	}
	return err
}

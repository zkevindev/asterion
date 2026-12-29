//go:build darwin

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type mobileEvent struct {
	Mirror                    string    `json:",omitempty"`
	Presence                  *presence `json:",omitempty"`
	Address, Error, Component string
	Percent                   int
	Until                     time.Time
}

type mobileHost struct {
	selector                                            string
	kind, root, component, home, work, exe, ip, address string
	port                                                int
}

func lanAddress() (string, error) {
	interfaces, _ := net.Interfaces()
	for _, iface := range interfaces {
		if !strings.HasPrefix(iface.Name, "en") || iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err == nil && p.Addr().Is4() && p.Addr().IsPrivate() {
				return p.Addr().String(), nil
			}
		}
	}
	return "", errors.New("请连接使用私有 IPv4 地址的局域网")
}

func (h mobileHost) command(ctx context.Context, args ...string) *exec.Cmd {
	bin := filepath.Join(h.component, "t3")
	if h.kind == "orca" {
		bin = filepath.Join(h.component, "bin/node")
		entry := "out/cli/index.js"
		if args[0] == "serve" {
			entry = "orcad-server.js"
			args = args[1:]
		}
		args = append([]string{filepath.Join(h.component, entry)}, args...)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = h.work
	// Do not pass the desktop's credentials, SSH agent, current Orca environment
	// or T3 profile through to a mobile session.
	data := filepath.Join(h.home, "data")
	cmd.Env = []string{
		"HOME=" + h.home, "PATH=" + filepath.Join(h.component, "bin") + ":/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin",
		"SHELL=/bin/zsh", "LANG=en_US.UTF-8", "TERM=xterm-256color", "NO_COLOR=1", "DO_NOT_TRACK=1",
		"ORCA_DAEMON_IDLE_SUSPEND_MS=5000", "T3CODE_HOME=" + data,
		"ORCA_USER_DATA=" + data, "ORCA_USER_DATA_PATH=" + data,
	}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func (h mobileHost) query(ctx context.Context, out any, args ...string) error {
	data, err := h.command(ctx, args...).Output()
	if err != nil {
		return errors.New("协议命令执行失败")
	}
	if err = json.Unmarshal(data, out); err != nil {
		return errors.New("无法识别协议响应")
	}
	return nil
}

func (h mobileHost) server(ctx context.Context) *exec.Cmd {
	_, port, _ := net.SplitHostPort(h.address)
	args := []string{"serve", "--host", h.ip, "--port", port, "--lan", "--no-browser"}
	if h.kind == "orca" {
		args = []string{"serve", "--bind", h.ip, "--port", port, "--refuse-public", "--no-pairing", "--json"}
	}
	cmd := h.command(ctx, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

func (h *mobileHost) prepare(ctx context.Context) error {
	if h.kind == "t3" {
		// T3 opens the socket before publishing the local CLI control plane.
		// Adding the same path is idempotent (ProjectAlreadyExistsError).
		for ctx.Err() == nil {
			data, err := h.command(ctx, "project", "add", "--title", "Asterion", h.work).CombinedOutput()
			if err == nil || bytes.Contains(data, []byte("ProjectAlreadyExistsError")) {
				return nil
			}
			time.Sleep(400 * time.Millisecond)
		}
		return errors.New("无法初始化 T3 项目")
	}
	return h.prepareOrca(ctx)
}

// Node child_process uses a connected Unix socket pair for stdio on
// macOS. Accept only private IPC, never a TTY, network socket or file.
func controlPipe(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	if info.Mode()&os.ModeNamedPipe != 0 {
		return true
	}
	if info.Mode()&os.ModeSocket == 0 {
		return false
	}
	peer, err := syscall.Getpeername(int(f.Fd()))
	_, local := peer.(*syscall.SockaddrUnix)
	return err == nil && local
}

// The plugin owns the control pipes. EOF also closes the network service.
func runMobile(kind string, port int, api *backend) error {
	if kind != "t3" && kind != "orca" {
		return errors.New("unknown mobile client")
	}
	if !controlPipe(os.Stdin) || !controlPipe(os.Stdout) {
		return errors.New("请从 Asterion Bridge 插件启动")
	}
	syscall.Umask(0077)
	enc := json.NewEncoder(os.Stdout)
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer cancel()
	refresh := make(chan struct{}, 1)
	syncControl := make(chan bool, 1)
	go func() {
		defer cancel()
		scan := bufio.NewScanner(os.Stdin)
		for scan.Scan() {
			if scan.Text() == "mirror-on" || scan.Text() == "mirror-off" {
				select {
				case syncControl <- scan.Text() == "mirror-on":
				case <-ctx.Done():
					return
				}
			}
			if scan.Text() == "pair" {
				select {
				case refresh <- struct{}{}:
				default:
				}
			}
		}
	}()
	err := serveMobile(ctx, kind, port, api, refresh, syncControl, enc)
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		_ = enc.Encode(mobileEvent{Error: err.Error()})
	}
	return err
}

func serveMobile(ctx context.Context, kind string, port int, api *backend, refresh <-chan struct{}, syncControl <-chan bool, enc *json.Encoder) error {
	if _, err := api.model(ctx); err != nil {
		return errors.New("请先在 Asterion 中启用聊天模型")
	}
	ip, err := lanAddress()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	home := filepath.Join(user, ".asterion", "mobile", kind)
	h := mobileHost{kind: kind, ip: ip, exe: exe, root: filepath.Dir(exe), home: home, work: filepath.Join(home, "Asterion"), port: port}
	h.address = net.JoinHostPort(ip, map[string]string{"t3": "24241", "orca": "24242"}[kind])
	if err := os.MkdirAll(h.work, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(home, "bridge.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("服务已在运行或正在退出")
	}
	if err := h.ensureComponents(ctx, enc); err != nil {
		return err
	}
	if kind == "t3" {
		if err := h.configureT3(); err != nil {
			return err
		}
	}
	probe, err := net.Listen("tcp4", h.address)
	if err != nil {
		return fmt.Errorf("地址不可用 %s", h.address)
	}
	probe.Close()
	lifetime, stop := context.WithCancel(ctx)
	cmd := h.server(lifetime)
	if err := cmd.Start(); err != nil {
		stop()
		return errors.New("无法启动协议组件，请检查安装")
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done); stop() }()
	defer func() { stop(); <-done }()
	startup, end := context.WithTimeout(lifetime, 80*time.Second)
	defer end()
	for {
		if startup.Err() != nil {
			return errors.New("协议服务启动失败，请检查端口和运行组件")
		}
		conn, err := net.DialTimeout("tcp4", h.address, 200*time.Millisecond)
		if err == nil {
			conn.Close()
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if err := h.prepare(startup); err != nil {
		return err
	}
	end()
	if kind == "t3" {
		h.prepareHistory(lifetime)
	}
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	ready := mobileEvent{Address: h.address}
	if err := enc.Encode(ready); err != nil {
		return err
	}
	// Keep status probes bounded and separate from pairing responses.
	report := func() error {
		probe, finish := context.WithTimeout(lifetime, 2500*time.Millisecond)
		defer finish()
		p := h.presence(probe, cmd.Process.Pid)
		return enc.Encode(mobileEvent{Presence: &p})
	}
	if err := report(); err != nil {
		return err
	}
	var stopMirror context.CancelFunc
	var mirrorStatus chan bool
	defer func() {
		if stopMirror != nil {
			stopMirror()
		}
	}()
	var qr *exec.Cmd
	var closed <-chan error
	defer func() {
		if qr != nil {
			_ = qr.Process.Kill()
			<-closed
		}
	}()
	for {
		select {
		case <-lifetime.Done():
			return errors.New("协议服务已停止")
		case enabled := <-syncControl:
			if stopMirror != nil {
				stopMirror()
				stopMirror = nil
				mirrorStatus = nil
			}
			if enabled {
				worker, cancelWorker := context.WithCancel(lifetime)
				stopMirror = cancelWorker
				updates := make(chan bool, 1)
				mirrorStatus = updates
				go h.mirror(worker, api, func(ok bool) {
					select {
					case updates <- ok:
					case <-worker.Done():
					}
				})
			}
		case ok := <-mirrorStatus:
			state := "ready"
			if !ok {
				state = "retry"
			}
			if err := enc.Encode(mobileEvent{Mirror: state}); err != nil {
				return err
			}
		case <-tick.C:
			if addr, _ := lanAddress(); addr != ip {
				return errors.New("局域网地址已变更，请重新启动服务")
			}
			if err := report(); err != nil {
				return err
			}
		case err := <-closed:
			qr, closed = nil, nil
			state := ready
			if err != nil {
				state.Error = "本机配对窗口已退出"
			}
			if err := enc.Encode(state); err != nil {
				return err
			}
		case <-refresh:
			if qr != nil {
				_ = qr.Process.Kill()
				<-closed
				qr, closed = nil, nil
			}
			issue, finish := context.WithTimeout(lifetime, 60*time.Second)
			offer, err := h.pair(issue)
			finish()
			state := ready
			if err == nil {
				qr, closed, err = h.showPairing(lifetime, offer)
				if err == nil {
					state.Until = offer.Until
				}
			}
			// A failed offer must not disconnect an already paired phone.
			if err != nil {
				state.Error = "配对码生成失败，请稍后重试"
			}
			if err := enc.Encode(state); err != nil {
				return err
			}
		}
	}
}

type pairingOffer struct {
	Link  string
	Until time.Time
}

// The QR credential is never sent to the shared plugin UI channel.
func (h mobileHost) showPairing(ctx context.Context, offer pairingOffer) (*exec.Cmd, <-chan error, error) {
	name := map[string]string{"t3": "T3 Code", "orca": "Orca"}[h.kind]
	data, err := json.Marshal(obj{"link": offer.Link, "expires": offer.Until.Unix(), "name": name})
	if err != nil {
		return nil, nil, err
	}
	cmd := exec.CommandContext(ctx, filepath.Join(h.root, "asterion-pair"))
	cmd.Stdin = bytes.NewReader(data)
	if err = cmd.Start(); err != nil {
		return nil, nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	return cmd, done, nil
}

func (h mobileHost) portArg() string { return strconv.Itoa(h.port) }

// Orca can keep PTYs alive after its network listener exits. End only
// our own managed chat, leaving independently created terminals alone.
func watchOwner(pid int) {
	for {
		time.Sleep(time.Second)
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			os.Exit(0)
		}
	}
}

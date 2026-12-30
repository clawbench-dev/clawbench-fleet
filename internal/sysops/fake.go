package sysops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Fake is an in-memory operating system used by --dev. It creates real
// directories under BaseDir and starts a tiny HTTP server for each running
// instance so the UI, health checks and upgrade flow work end to end without
// root or systemd.
type Fake struct {
	BaseDir    string
	InstallDir string

	mu        sync.Mutex
	users     map[string]int
	units     map[string]*fakeUnit
	shells    map[string]string
	passwords map[string]string
}

type fakeUnit struct {
	content   string
	port      int
	username  string
	version   string
	enabled   bool
	server    *http.Server
	startedAt time.Time
	logs      []string
}

var (
	fakePortRe    = regexp.MustCompile(`--port\s+(\d+)`)
	fakeUserRe    = regexp.MustCompile(`(?m)^User=(\S+)`)
	fakeClosedRe  = regexp.MustCompile(`(?m)^#\s*clawbench-fake: closed\s*$`)
	fakeVersionRe = regexp.MustCompile(`echo\s+([^\s;]+)`)
	fakePathRe    = regexp.MustCompile(`(?m)^ExecStart=(\S+)`)
)

func NewFake(baseDir, installDir string) *Fake {
	f := &Fake{
		BaseDir:    baseDir,
		InstallDir: installDir,
		users:      map[string]int{},
		units:      map[string]*fakeUnit{},
		shells:     map[string]string{},
		passwords:  map[string]string{},
	}
	_ = os.MkdirAll(filepath.Join(baseDir, "homes"), 0o755)
	_ = os.MkdirAll(filepath.Join(baseDir, "units"), 0o755)
	f.loadUnits()
	return f
}

// loadUnits restores units from disk so restarting the dev server brings the
// demo instances back. Production state comes from systemd, not this file.
func (f *Fake) loadUnits() {
	entries, err := os.ReadDir(filepath.Join(f.BaseDir, "units"))
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".service") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(f.BaseDir, "units", entry.Name()))
		if err != nil {
			continue
		}
		content := string(data)
		port := 0
		if m := fakePortRe.FindStringSubmatch(content); len(m) == 2 {
			port, _ = strconv.Atoi(m[1])
		}
		username := ""
		if m := fakeUserRe.FindStringSubmatch(content); len(m) == 2 {
			username = m[1]
		}
		f.units[entry.Name()] = &fakeUnit{content: content, port: port, username: username, version: fakeUnitVersion(content), enabled: true}
		_ = f.Start(context.Background(), entry.Name())
	}
}

func (f *Fake) Mode() string { return "dev" }

func (f *Fake) UserExists(ctx context.Context, username string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.users[username]
	if ok {
		return true, nil
	}
	_, err := os.Stat(filepath.Join(f.BaseDir, "homes", username))
	return err == nil, nil
}

func (f *Fake) CreateUser(ctx context.Context, username string, uid int) error {
	home := filepath.Join(f.BaseDir, "homes", username)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	f.mu.Lock()
	f.users[username] = uid
	f.shells[username] = "/usr/sbin/nologin"
	f.mu.Unlock()
	return nil
}

func (f *Fake) DeleteUser(ctx context.Context, username string) error {
	f.mu.Lock()
	delete(f.users, username)
	delete(f.shells, username)
	delete(f.passwords, username)
	f.mu.Unlock()
	return nil
}

func (f *Fake) SetPassword(ctx context.Context, username, password string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.users[username]; !ok {
		return fmt.Errorf("user %s not found", username)
	}
	f.passwords[username] = password
	return nil
}

func (f *Fake) SetShell(ctx context.Context, username, shell string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.users[username]; !ok {
		return fmt.Errorf("user %s not found", username)
	}
	f.shells[username] = shell
	return nil
}

func (f *Fake) LockPassword(ctx context.Context, username string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.users[username]; !ok {
		return fmt.Errorf("user %s not found", username)
	}
	delete(f.passwords, username)
	return nil
}

// KillUserProcesses stops the simulated instance owned by the account, which
// is the only process the fake knows about.
func (f *Fake) KillUserProcesses(ctx context.Context, username string) error {
	f.mu.Lock()
	var units []string
	for name, u := range f.units {
		if u.username == username && u.server != nil {
			units = append(units, name)
		}
	}
	f.mu.Unlock()
	for _, name := range units {
		_ = f.Stop(ctx, name)
	}
	return nil
}

// UserProcesses reports the simulated instance as the account's only process,
// which is what the delete dialog lists in --dev.
func (f *Fake) UserProcesses(ctx context.Context, username string) ([]UserProcess, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []UserProcess
	for _, u := range f.units {
		if u.username != username || u.server == nil {
			continue
		}
		out = append(out, UserProcess{PID: os.Getpid(), Command: fakeExecLine(u.content, u.port)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Command < out[j].Command })
	return out, nil
}

// fakeExecLine prefers the unit's ExecStart so the dialog shows the same text
// production would, and falls back to a plausible command for older units.
func fakeExecLine(content string, port int) string {
	for _, line := range strings.Split(content, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "ExecStart="); ok && rest != "" {
			return rest
		}
	}
	return fmt.Sprintf("clawbench --port %d", port)
}

// SSHStatus reports a healthy sshd so the dev UI shows the same green state
// as a correctly configured production server.
func (f *Fake) SSHStatus(ctx context.Context) (SSHStatus, error) {
	return SSHStatus{Installed: true, Running: true, PasswordAuth: true, Port: 22}, nil
}

func (f *Fake) LookupIDs(ctx context.Context, username string) (int, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	uid, ok := f.users[username]
	if !ok {
		return 0, 0, fmt.Errorf("user %s not found", username)
	}
	return uid, uid, nil
}

func (f *Fake) UsedUIDs(ctx context.Context) (map[int]bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[int]bool{}
	for _, uid := range f.users {
		out[uid] = true
	}
	return out, nil
}

func (f *Fake) Chown(ctx context.Context, path string, uid, gid int) error {
	return nil
}

// ListUsers enumerates the simulated homes directory. Users restored from a
// previous dev run have no UID in memory, so they get a stable placeholder.
func (f *Fake) ListUsers(ctx context.Context) ([]UserInfo, error) {
	entries, err := os.ReadDir(filepath.Join(f.BaseDir, "homes"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	f.mu.Lock()
	known := make(map[string]int, len(f.users))
	for name, uid := range f.users {
		known[name] = uid
	}
	f.mu.Unlock()

	var out []UserInfo
	for i, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		uid, ok := known[name]
		if !ok {
			uid = 3000 + i
		}
		out = append(out, UserInfo{
			Username: name,
			UID:      uid,
			GID:      uid,
			Home:     filepath.Join(f.BaseDir, "homes", name),
		})
	}
	return out, nil
}

func (f *Fake) ReadUnit(ctx context.Context, unit string) (string, error) {
	f.mu.Lock()
	u, ok := f.units[unit]
	f.mu.Unlock()
	if ok {
		return u.content, nil
	}
	data, err := os.ReadFile(filepath.Join(f.BaseDir, "units", unit))
	if os.IsNotExist(err) {
		return "", nil
	}
	return string(data), err
}

func (f *Fake) StopPortOwner(ctx context.Context, port int, username string) error {
	f.mu.Lock()
	var targets []string
	for name, u := range f.units {
		if u.port == port && u.username == username && u.server != nil {
			targets = append(targets, name)
		}
	}
	f.mu.Unlock()
	for _, name := range targets {
		_ = f.Stop(ctx, name)
	}
	return nil
}

func (f *Fake) Listeners(ctx context.Context) ([]Listener, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Listener
	for _, u := range f.units {
		if u.server == nil || u.port == 0 || u.username == "" {
			continue
		}
		out = append(out, Listener{
			Username: u.username,
			Port:     u.port,
			Command:  u.content,
			Home:     filepath.Join(f.BaseDir, "homes", u.username),
		})
	}
	return out, nil
}

func (f *Fake) WriteUnit(ctx context.Context, unit, content string) error {
	port := 0
	if m := fakePortRe.FindStringSubmatch(content); len(m) == 2 {
		port, _ = strconv.Atoi(m[1])
	}
	username := ""
	if m := fakeUserRe.FindStringSubmatch(content); len(m) == 2 {
		username = m[1]
	}
	f.mu.Lock()
	u, ok := f.units[unit]
	if !ok {
		u = &fakeUnit{}
		f.units[unit] = u
	}
	u.content = content
	u.port = port
	u.username = username
	u.version = fakeUnitVersion(content)
	f.mu.Unlock()
	return os.WriteFile(filepath.Join(f.BaseDir, "units", unit), []byte(content), 0o644)
}

func (f *Fake) RemoveUnit(ctx context.Context, unit string) error {
	f.mu.Lock()
	u, ok := f.units[unit]
	f.mu.Unlock()
	if ok {
		f.stopUnit(u)
	}
	f.mu.Lock()
	delete(f.units, unit)
	f.mu.Unlock()
	_ = os.Remove(filepath.Join(f.BaseDir, "units", unit))
	return nil
}

func (f *Fake) DaemonReload(ctx context.Context) error { return nil }

func (f *Fake) Enable(ctx context.Context, unit string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.units[unit]; ok {
		u.enabled = true
	}
	return nil
}

func (f *Fake) Disable(ctx context.Context, unit string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.units[unit]; ok {
		u.enabled = false
	}
	return nil
}

func (f *Fake) Start(ctx context.Context, unit string) error {
	f.mu.Lock()
	u, ok := f.units[unit]
	if !ok {
		f.mu.Unlock()
		return fmt.Errorf("unit %s not found", unit)
	}
	if u.server != nil {
		f.mu.Unlock()
		return nil
	}
	port := u.port
	username := u.username
	version := u.version
	if version == "" {
		version = f.currentVersion()
	}
	// A unit that must not come up (server closed, health never passes) is
	// marked with a comment line in its file, the way a broken unit would be
	// marked by configuration.
	closed := fakeClosedRe.MatchString(u.content)
	f.mu.Unlock()

	if port < 1 {
		return fmt.Errorf("unit %s has no port", unit)
	}
	if closed {
		return nil
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return fmt.Errorf("listen on %d: %w", port, err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"app":      "clawbench",
			"version":  version,
			"protocol": 1,
			"pid":      os.Getpid(),
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>Clawbench dev</title>
<style>body{font-family:system-ui,sans-serif;background:#0f172a;color:#e2e8f0;display:grid;place-items:center;height:100vh;margin:0}
.card{background:#1e293b;padding:40px 56px;border-radius:16px;border:1px solid #334155;text-align:center}
code{color:#93c5fd}</style></head><body><div class="card">
<h1>Clawbench 开发实例</h1><p>用户：<code>%s</code></p><p>版本：<code>%s</code></p><p>端口：<code>%d</code></p>
<p style="color:#94a3b8">这是 --dev 模式下的模拟实例，不是真的 Clawbench。</p></div></body></html>`,
			username, version, port)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()

	f.mu.Lock()
	u.server = srv
	u.startedAt = time.Now()
	u.logs = append(u.logs, fmt.Sprintf("%s started on :%d (version %s)", time.Now().Format(time.RFC3339), port, version))
	f.mu.Unlock()
	return nil
}

func (f *Fake) Stop(ctx context.Context, unit string) error {
	f.mu.Lock()
	u, ok := f.units[unit]
	f.mu.Unlock()
	if !ok {
		return nil
	}
	f.stopUnit(u)
	return nil
}

func (f *Fake) stopUnit(u *fakeUnit) {
	f.mu.Lock()
	srv := u.server
	u.server = nil
	u.logs = append(u.logs, fmt.Sprintf("%s stopped", time.Now().Format(time.RFC3339)))
	f.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

func (f *Fake) Restart(ctx context.Context, unit string) error {
	if err := f.Stop(ctx, unit); err != nil {
		return err
	}
	return f.Start(ctx, unit)
}

func (f *Fake) IsActive(ctx context.Context, unit string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.units[unit]
	return ok && u.server != nil, nil
}

func (f *Fake) Journal(ctx context.Context, unit string, lines int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.units[unit]
	if !ok {
		return "", nil
	}
	if lines < 1 || lines > len(u.logs) {
		lines = len(u.logs)
	}
	start := len(u.logs) - lines
	if start < 0 {
		start = 0
	}
	return strings.Join(u.logs[start:], "\n") + "\n", nil
}

func (f *Fake) Metrics(ctx context.Context, unit string) (Metrics, error) {
	f.mu.Lock()
	u, ok := f.units[unit]
	f.mu.Unlock()
	if !ok || u.server == nil {
		return Metrics{}, nil
	}
	seed := len(unit)
	return Metrics{
		CPUPercent:  0.4 + float64(seed%7)*0.6,
		MemoryBytes: int64(80+seed%40) * 1024 * 1024,
		PIDs:        2 + seed%5,
	}, nil
}

func (f *Fake) DiskUsage(ctx context.Context, path string) (int64, error) {
	var total int64
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // skip unreadable entries; one permission error must not hide the total
		}
		if d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	if os.IsNotExist(err) {
		return 0, nil
	}
	return total, err
}

func (f *Fake) ListUnits(ctx context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.units))
	for unit := range f.units {
		out = append(out, unit)
	}
	return out, nil
}

// fakeUnitVersion reads the version out of the unit's ExecStart path, the way
// a real unit names its own version directory. Units that still point at the
// shared "current" symlink report whatever that symlink points at.
func fakeUnitVersion(content string) string {
	m := fakePathRe.FindStringSubmatch(content)
	if len(m) != 2 {
		return ""
	}
	dir := filepath.Dir(m[1])
	// Only ".../versions/<版本>/clawbench" names a version. Anything else
	// (a plain path, the shared "current" symlink) reports "" so Start falls
	// back to the symlink target.
	if filepath.Base(filepath.Dir(dir)) != "versions" {
		return ""
	}
	return filepath.Base(dir)
}

func (f *Fake) currentVersion() string {
	target, err := os.Readlink(filepath.Join(f.InstallDir, "current"))
	if err != nil {
		return "dev-1.0.0"
	}
	return filepath.Base(target)
}

// NpmVersions pretends the package has a few published versions so the whole
// npm install flow can be exercised in --dev.
func (f *Fake) NpmVersions(ctx context.Context, pkg, registry string) ([]string, error) {
	return []string{"0.141.0", "0.142.0", "0.143.0"}, nil
}

// NpmInstall writes a tiny shell script where the real binary would be, so the
// version validation and the symlink switch behave exactly like production.
func (f *Fake) NpmInstall(ctx context.Context, prefix, pkg, version, registry string) error {
	bin, err := NpmBinaryPath(prefix, pkg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		return err
	}
	script := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo " + version + "; exit 0; fi\nexit 0\n"
	return os.WriteFile(bin, []byte(script), 0o755)
}

func (f *Fake) NpmRegistry(ctx context.Context) (string, error) {
	return "https://registry.npmjs.org/", nil
}

// CheckupVersion reads the version from the script the fake installs, so an
// uploaded dev binary reports the same version the real one would.
func (f *Fake) CheckupVersion(ctx context.Context, path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if m := fakeVersionRe.FindStringSubmatch(string(data)); len(m) == 2 {
		return m[1], nil
	}
	return "", errors.New("程序没有输出版本号")
}

// ReplaceSelf overwrites the dev copy of the platform binary. --dev runs from
// the build directory, so it uses the same backup-and-swap as production but
// never restarts anything: the dev server keeps running whatever was started.
func (f *Fake) ReplaceSelf(src, dst string) error {
	if err := copySelfFile(src, dst+".bak"); err != nil {
		return err
	}
	return copySelfFile(src, dst)
}

// RestartSelf is a no-op in dev: there is no unit to restart, and killing the
// dev server would end the session the operator is working in.
func (f *Fake) RestartSelf(ctx context.Context) error { return nil }

// PortHolders reports a simulated holder for ports a fake unit listens on. The
// dev server itself is never a systemd unit, so nothing is ever marked Self.
func (f *Fake) PortHolders(ctx context.Context, port int, username string) ([]PortHolder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if username != "" {
		if _, ok := f.users[username]; !ok {
			return nil, fmt.Errorf("账号 %s 不存在", username)
		}
	}
	for _, u := range f.units {
		if u.port == port && u.server != nil {
			return []PortHolder{{PID: os.Getpid()}}, nil
		}
	}
	return nil, nil
}

// KillProcess is never reached in dev: the only process a fake could report is
// the dev server itself, and ending it would close the session in progress.
func (f *Fake) KillProcess(ctx context.Context, pid int) error {
	if pid == os.Getpid() {
		return errors.New("不会停掉正在运行这次操作的进程")
	}
	return nil
}

func copySelfFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o755) //nolint:gosec // the platform binary must be executable
}

// Package agent 是节点侧常驻进程：向控制面拉取期望配置，落到本地 Xray 进程，
// 并把用户流量与系统状态回报给控制面。
package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"xpanel/internal/xstats"
)

type Config struct {
	PanelURL string
	Token    string
	DataDir  string
	XrayBin  string
	Interval time.Duration
	Insecure bool
	Version  string
}

type Agent struct {
	cfg  Config
	http *http.Client

	mu      sync.Mutex
	proc    *exec.Cmd
	procErr string
	started bool

	appliedVersion int64
	lastCPUTotal   uint64
	lastCPUIdle    uint64
	xrayVersion    string
	lastErr        string
}

type syncRequest struct {
	AgentVersion   string          `json:"agent_version"`
	Hostname       string          `json:"hostname"`
	OS             string          `json:"os"`
	Arch           string          `json:"arch"`
	XrayVersion    string          `json:"xray_version"`
	CPUPct         float64         `json:"cpu_pct"`
	MemPct         float64         `json:"mem_pct"`
	UptimeSecs     int64           `json:"uptime_secs"`
	NetUp          int64           `json:"net_up"`
	NetDown        int64           `json:"net_down"`
	AppliedVersion int64           `json:"applied_version"`
	Error          string          `json:"error"`
	Users          []agentUserInfo `json:"users"`
}

type agentUserInfo struct {
	ID   string `json:"id"`
	Up   int64  `json:"up"`
	Down int64  `json:"down"`
}

type syncResponse struct {
	ConfigVersion int64             `json:"config_version"`
	SyncInterval  int               `json:"sync_interval"`
	Config        json.RawMessage   `json:"config"`
	Files         map[string]string `json:"files"`
	ConfigError   string            `json:"config_error"`
	Disabled      bool              `json:"disabled"`
	NodeName      string            `json:"node_name"`
	ConfigHash    string            `json:"config_hash"`
}

func New(cfg Config) *Agent {
	if cfg.Interval <= 0 {
		cfg.Interval = 10 * time.Second
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if cfg.Insecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return &Agent{
		cfg: cfg,
		http: &http.Client{
			Timeout:   45 * time.Second,
			Transport: tr,
		},
	}
}

func (a *Agent) Run(ctx context.Context) error {
	if err := os.MkdirAll(a.cfg.DataDir, 0o750); err != nil {
		return err
	}
	a.loadState()
	a.resumeXray()
	if v, err := exec.Command(a.cfg.XrayBin, "version").Output(); err == nil {
		a.xrayVersion = parseXrayVersion(string(v))
	}

	interval := a.cfg.Interval
	for {
		select {
		case <-ctx.Done():
			a.stopXray()
			return nil
		default:
		}
		next, err := a.syncOnce(ctx)
		if err != nil {
			a.lastErr = err.Error()
			log.Printf("同步失败: %v", err)
		} else {
			a.lastErr = ""
		}
		if next > 0 {
			interval = next
		}
		select {
		case <-ctx.Done():
			a.stopXray()
			return nil
		case <-time.After(interval):
		}
	}
}

func (a *Agent) syncOnce(ctx context.Context) (time.Duration, error) {
	info := a.systemInfo()
	req := syncRequest{
		AgentVersion:   a.cfg.Version,
		Hostname:       info.Hostname,
		OS:             runtime.GOOS,
		Arch:           runtime.GOARCH,
		XrayVersion:    a.xrayVersion,
		CPUPct:         info.CPUPct,
		MemPct:         info.MemPct,
		UptimeSecs:     info.Uptime,
		NetUp:          info.NetUp,
		NetDown:        info.NetDown,
		AppliedVersion: a.appliedVersion,
		Error:          a.procErr,
	}
	for id, t := range a.collectUserStats(ctx) {
		req.Users = append(req.Users, agentUserInfo{ID: id, Up: t.Up, Down: t.Down})
	}

	body, _ := json.Marshal(req)
	url := strings.TrimRight(a.cfg.PanelURL, "/") + "/api/agent/sync"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-Node-Token", a.cfg.Token)
	resp, err := a.http.Do(httpReq)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("面板返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var sr syncResponse
	if err := json.Unmarshal(raw, &sr); err != nil {
		return 0, err
	}
	if sr.ConfigError != "" {
		log.Printf("面板生成配置失败: %s", sr.ConfigError)
	}
	if sr.Disabled {
		log.Printf("节点已在面板停用，停止 Xray")
		a.stopXray()
		return time.Duration(sr.SyncInterval) * time.Second, nil
	}
	if len(sr.Config) > 0 {
		if err := a.apply(ctx, sr); err != nil {
			a.procErr = "应用配置失败: " + err.Error()
			log.Printf("%s", a.procErr)
			return time.Duration(sr.SyncInterval) * time.Second, nil
		}
		a.procErr = ""
	}
	if sr.SyncInterval >= 5 {
		return time.Duration(sr.SyncInterval) * time.Second, nil
	}
	return 0, nil
}

func (a *Agent) apply(ctx context.Context, sr syncResponse) error {
	// 面板侧用的绝对路径是 /var/lib/xpanel，若 agent 数据目录不同则需要重写
	confText := strings.ReplaceAll(string(sr.Config), "/var/lib/xpanel", a.cfg.DataDir)

	sum := sha256.Sum256([]byte(confText))
	newHash := hex.EncodeToString(sum[:])
	confPath := filepath.Join(a.cfg.DataDir, "config.json")
	old, err := os.ReadFile(confPath)
	if err == nil && sha256.Sum256(old) == sum && a.running() {
		a.appliedVersion = sr.ConfigVersion
		return nil
	}

	for name, content := range sr.Files {
		p := filepath.Join(a.cfg.DataDir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			return fmt.Errorf("写入 %s 失败: %w", name, err)
		}
	}
	if err := os.WriteFile(confPath, []byte(confText), 0o600); err != nil {
		return err
	}
	log.Printf("配置变更（v%d，%s），重启 Xray", sr.ConfigVersion, newHash[:8])
	a.stopXray()
	if err := a.startXray(); err != nil {
		return err
	}
	a.appliedVersion = sr.ConfigVersion
	a.saveState(newHash)
	return nil
}

// ---------- xray 进程管理 ----------

func (a *Agent) confPath() string { return filepath.Join(a.cfg.DataDir, "config.json") }

func (a *Agent) running() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.proc != nil && a.proc.Process != nil
}

func (a *Agent) resumeXray() {
	if _, err := os.Stat(a.confPath()); err != nil {
		return
	}
	if err := a.startXray(); err != nil {
		log.Printf("按上次配置启动 Xray 失败: %v", err)
	}
}

func (a *Agent) startXray() error {
	a.mu.Lock()
	if a.proc != nil {
		a.mu.Unlock()
		return nil
	}
	logPath := filepath.Join(a.cfg.DataDir, "xray.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		a.mu.Unlock()
		return err
	}
	cmd := exec.Command(a.cfg.XrayBin, "run", "-config", a.confPath())
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		logFile.Close()
		a.mu.Unlock()
		return err
	}
	a.proc = cmd
	a.started = true
	proc := cmd
	a.mu.Unlock()

	log.Printf("Xray 已启动 pid=%d", cmd.Process.Pid)
	go func() {
		err := proc.Wait()
		a.mu.Lock()
		if a.proc == proc {
			a.proc = nil
		}
		a.mu.Unlock()
		logFile.Close()
		if err != nil {
			a.procErr = "Xray 退出: " + err.Error()
			log.Printf("Xray 进程退出: %v", err)
		}
	}()

	// 等待本地 stats/api 就绪
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_, err := xstats.QueryUserStats(ctx, "127.0.0.1:10085")
		cancel()
		if err == nil {
			return nil
		}
		if !a.running() {
			return errors.New("Xray 启动后立即退出，请查看 xray.log")
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil
}

func (a *Agent) stopXray() {
	a.mu.Lock()
	proc := a.proc
	a.proc = nil
	a.mu.Unlock()
	if proc == nil || proc.Process == nil {
		return
	}
	_ = proc.Process.Signal(os.Interrupt)
	done := make(chan struct{})
	go func() {
		_ = proc.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = proc.Process.Kill()
	}
}

func (a *Agent) collectUserStats(ctx context.Context) map[string]xstats.Traffic {
	if !a.running() {
		return nil
	}
	qctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	stats, err := xstats.QueryUserStats(qctx, "127.0.0.1:10085")
	if err != nil {
		return nil
	}
	return stats
}

// ---------- 状态文件 ----------

type state struct {
	AppliedVersion int64  `json:"applied_version"`
	ConfigHash     string `json:"config_hash"`
}

func (a *Agent) statePath() string { return filepath.Join(a.cfg.DataDir, "state.json") }

func (a *Agent) loadState() {
	b, err := os.ReadFile(a.statePath())
	if err != nil {
		return
	}
	var st state
	if json.Unmarshal(b, &st) == nil {
		a.appliedVersion = st.AppliedVersion
	}
}

func (a *Agent) saveState(hash string) {
	st := state{AppliedVersion: a.appliedVersion, ConfigHash: hash}
	b, _ := json.Marshal(st)
	_ = os.WriteFile(a.statePath(), b, 0o600)
}

// ---------- 系统信息 ----------

type sysInfo struct {
	Hostname string
	CPUPct   float64
	MemPct   float64
	Uptime   int64
	NetUp    int64
	NetDown  int64
}

func (a *Agent) systemInfo() sysInfo {
	info := sysInfo{Hostname: hostname()}
	if b, err := os.ReadFile("/proc/stat"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if !strings.HasPrefix(line, "cpu ") {
				continue
			}
			fields := strings.Fields(line)[1:]
			var vals []uint64
			for _, f := range fields {
				v, _ := strconv.ParseUint(f, 10, 64)
				vals = append(vals, v)
			}
			if len(vals) >= 4 {
				var total uint64
				for _, v := range vals {
					total += v
				}
				idle := vals[3]
				if a.lastCPUTotal > 0 && total > a.lastCPUTotal {
					dt := total - a.lastCPUTotal
					di := idle - a.lastCPUIdle
					if dt > 0 {
						info.CPUPct = float64(dt-di) / float64(dt) * 100
					}
				}
				a.lastCPUTotal, a.lastCPUIdle = total, idle
			}
			break
		}
	}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		var total, avail uint64
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			v, _ := strconv.ParseUint(f[1], 10, 64)
			switch f[0] {
			case "MemTotal:":
				total = v
			case "MemAvailable:":
				avail = v
			}
		}
		if total > 0 {
			info.MemPct = float64(total-avail) / float64(total) * 100
		}
	}
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		f := strings.Fields(string(b))
		if len(f) > 0 {
			up, _ := strconv.ParseFloat(f[0], 64)
			info.Uptime = int64(up)
		}
	}
	if b, err := os.ReadFile("/proc/net/dev"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			i := strings.Index(line, ":")
			if i < 0 {
				continue
			}
			iface := strings.TrimSpace(line[:i])
			if iface == "lo" || strings.HasPrefix(iface, "veth") || strings.HasPrefix(iface, "docker") {
				continue
			}
			f := strings.Fields(line[i+1:])
			if len(f) < 9 {
				continue
			}
			rx, _ := strconv.ParseInt(f[0], 10, 64)
			tx, _ := strconv.ParseInt(f[8], 10, 64)
			info.NetUp += tx
			info.NetDown += rx
		}
	}
	return info
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return "unknown"
	}
	if i := strings.Index(h, "."); i > 0 {
		return h[:i]
	}
	return h
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

// parseXrayVersion 从 `xray version` 输出里取出版本号，如 26.11.9。
func parseXrayVersion(s string) string {
	re := regexp.MustCompile(`(\d+\.\d+\.\d+)`)
	if m := re.FindString(s); m != "" {
		return m
	}
	return firstLine(s)
}

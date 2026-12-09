// Package panel 实现控制面 HTTP API：管理台接口、订阅接口、agent 同步接口。
package panel

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"xpanel/internal/store"
	"xpanel/internal/xrayconf"
)

const (
	sessionCookie = "xp_sid"
	sessionTTL    = 30 * 24 * time.Hour
	agentTimeout  = 90 * time.Second
	csrfHeader    = "X-XP-Request"
)

type Server struct {
	store   *store.Store
	version string
	started time.Time
	dataDir string
}

func New(st *store.Store, version, dataDir string) *Server {
	return &Server{store: st, version: version, started: time.Now(), dataDir: dataDir}
}

// Handler 组装完整路由。
func (s *Server) Handler(static http.Handler) http.Handler {
	mux := http.NewServeMux()

	// 管理台
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.handleLogout)
	mux.HandleFunc("GET /api/me", s.auth(s.handleMe))
	mux.HandleFunc("GET /api/overview", s.auth(s.handleOverview))
	mux.HandleFunc("GET /api/nodes", s.auth(s.handleListNodes))
	mux.HandleFunc("POST /api/nodes", s.auth(s.handleCreateNode))
	mux.HandleFunc("GET /api/nodes/{id}", s.auth(s.handleGetNode))
	mux.HandleFunc("PATCH /api/nodes/{id}", s.auth(s.handleUpdateNode))
	mux.HandleFunc("DELETE /api/nodes/{id}", s.auth(s.handleDeleteNode))
	mux.HandleFunc("POST /api/nodes/{id}/token", s.auth(s.handleRotateToken))
	mux.HandleFunc("POST /api/nodes/{id}/regen", s.auth(s.handleRegenNode))
	mux.HandleFunc("POST /api/nodes/{id}/move", s.auth(s.handleMoveNode))
	mux.HandleFunc("GET /api/nodes/{id}/config", s.auth(s.handleNodeConfig))
	mux.HandleFunc("GET /api/users", s.auth(s.handleListUsers))
	mux.HandleFunc("POST /api/users", s.auth(s.handleCreateUser))
	mux.HandleFunc("POST /api/users/bulk", s.auth(s.handleBulkUsers))
	mux.HandleFunc("GET /api/users/{id}", s.auth(s.handleGetUser))
	mux.HandleFunc("PATCH /api/users/{id}", s.auth(s.handleUpdateUser))
	mux.HandleFunc("DELETE /api/users/{id}", s.auth(s.handleDeleteUser))
	mux.HandleFunc("POST /api/users/{id}/reset", s.auth(s.handleResetUsage))
	mux.HandleFunc("GET /api/users/{id}/subscription", s.auth(s.handleUserSubscription))
	mux.HandleFunc("GET /api/settings", s.auth(s.handleGetSettings))
	mux.HandleFunc("PUT /api/settings", s.auth(s.handleUpdateSettings))
	mux.HandleFunc("POST /api/password", s.auth(s.handleChangePassword))
	mux.HandleFunc("PUT /api/admin", s.auth(s.handleRenameAdmin))
	mux.HandleFunc("GET /api/status", s.auth(s.handleStatus))
	mux.HandleFunc("GET /api/backup", s.auth(s.handleBackup))
	mux.HandleFunc("POST /api/restore", s.auth(s.handleRestore))

	// 节点 agent
	mux.HandleFunc("POST /api/agent/sync", s.handleAgentSync)

	// 订阅（公开）
	mux.HandleFunc("GET /sub/{token}", s.handleSubscribe)

	// 静态资源与 SPA
	mux.Handle("/", static)
	return mux
}

// ---------- 基础工具 ----------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func readJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return errors.New("空请求体")
	}
	return json.Unmarshal(b, v)
}

func idFrom(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil
}

// ---------- 鉴权 ----------

func (s *Server) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || !s.store.ValidSession(c.Value) {
			writeErr(w, http.StatusUnauthorized, "未登录或会话已过期")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get(csrfHeader) == "" {
				writeErr(w, http.StatusBadRequest, "缺少请求标记")
				return
			}
		}
		h(w, r)
	}
}

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	if err := s.store.CheckAdmin(req.Username, req.Password); err != nil {
		time.Sleep(300 * time.Millisecond)
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	tok, err := s.store.CreateSession(sessionTTL, r.UserAgent())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建会话失败")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: tok, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: int(sessionTTL / time.Second),
	})
	s.store.CleanupSessions()
	writeJSON(w, 200, map[string]any{"ok": true, "username": s.store.AdminUsername()})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = s.store.DeleteSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"username": s.store.AdminUsername(),
		"version":  s.version,
		"uptime":   int64(time.Since(s.started).Seconds()),
		"panel":    s.store.GetSetting("panel_name", "xpanel"),
	})
}

// ---------- 概览 ----------

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	nodes, err := s.store.ListNodes()
	if err != nil {
		writeErr(w, 500, "读取节点失败")
		return
	}
	total, enabled, err := s.store.CountUsers()
	if err != nil {
		writeErr(w, 500, "读取用户失败")
		return
	}
	up, down := s.store.TotalUsage()
	todayUp, todayDown := s.store.TodayUsage()
	online := 0
	active := 0
	for _, n := range nodes {
		if n.Status == store.StatusOnline {
			online++
		}
		if n.Enabled {
			active++
		}
	}
	ups, downs, _ := s.store.TrafficSeries(14)
	top, _ := s.store.TopUsers(5)

	labels := make([]string, len(ups))
	for i := range labels {
		labels[i] = time.Now().UTC().AddDate(0, 0, -(len(ups) - 1 - i)).Format("01-02")
	}
	sum := func(a []int64) int64 {
		var t int64
		for _, v := range a {
			t += v
		}
		return t
	}
	writeJSON(w, 200, map[string]any{
		"totals": map[string]any{
			"users":        total,
			"users_active": enabled,
			"nodes":        len(nodes),
			"nodes_online": online,
			"nodes_active": active,
			"up":           up,
			"down":         down,
			"today_up":     todayUp,
			"today_down":   todayDown,
			"series_up":    sum(ups),
			"series_down":  sum(downs),
		},
		"series":     map[string]any{"labels": labels, "up": ups, "down": downs},
		"nodes":      nodes,
		"top_users":  top,
		"panel_name": s.store.GetSetting("panel_name", "xpanel"),
		"version":    s.version,
	})
}

// ---------- 节点 ----------

type nodeReq struct {
	Name      string `json:"name"`
	Address   string `json:"address"`
	Port      int    `json:"port"`
	Transport string `json:"transport"`
	Security  string `json:"security"`
	SNI       string `json:"sni"`
	Dest      string `json:"dest"`
	Path      string `json:"path"`
	Flow      string `json:"flow"`
	CertPEM   string `json:"cert_pem"`
	KeyPEM    string `json:"key_pem"`
	Note      string `json:"note"`
	Enabled   *bool  `json:"enabled"`
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	nodes, err := s.store.ListNodes()
	if err != nil {
		writeErr(w, 500, "读取节点失败")
		return
	}
	writeJSON(w, 200, map[string]any{"nodes": nodes})
}

func (s *Server) handleGetNode(w http.ResponseWriter, r *http.Request) {
	id, ok := idFrom(r)
	if !ok {
		writeErr(w, 400, "无效的节点 ID")
		return
	}
	n, err := s.store.GetNode(id)
	if err != nil {
		writeErr(w, 404, "节点不存在")
		return
	}
	writeJSON(w, 200, map[string]any{"node": n, "sub_protocol": n.Transport + "+" + n.Security})
}

func (s *Server) handleCreateNode(w http.ResponseWriter, r *http.Request) {
	var req nodeReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Address = strings.TrimSpace(req.Address)
	if req.Name == "" || req.Address == "" {
		writeErr(w, 400, "节点名称与地址不能为空")
		return
	}
	if req.Port == 0 {
		req.Port = 443
	}
	if req.Transport == "" {
		req.Transport = "tcp"
	}
	if req.Security == "" {
		req.Security = "reality"
	}
	n := &store.Node{
		Name: req.Name, Address: req.Address, Port: req.Port, Transport: req.Transport,
		Security: req.Security, SNI: req.SNI, Dest: req.Dest, Path: req.Path, Flow: req.Flow,
		CertPEM: req.CertPEM, KeyPEM: req.KeyPEM, Note: req.Note, Enabled: true,
	}
	if req.Enabled != nil {
		n.Enabled = *req.Enabled
	}
	if n.Security == "reality" {
		priv, pub, err := xrayconf.GenerateRealityKeys()
		if err != nil {
			writeErr(w, 500, "生成 Reality 密钥失败")
			return
		}
		n.PrivateKey, n.PublicKey = priv, pub
		n.ShortID = xrayconf.RandomShortID()
		if n.SNI == "" {
			n.SNI = xrayconf.DefaultDNSSN
		}
		if n.Dest == "" {
			n.Dest = xrayconf.DefaultDest
		}
		if n.Transport == "" || n.Transport == "tcp" {
			n.Flow = "xtls-rprx-vision"
		}
	}
	if n.Transport == "ws" && n.Path == "" {
		n.Path = xrayconf.RandomPath()
	}
	if err := s.store.CreateNode(n); err != nil {
		writeErr(w, 400, "创建节点失败："+err.Error())
		return
	}
	_ = s.store.BumpNodeVersion(n.ID)
	n, _ = s.store.GetNode(n.ID)
	writeJSON(w, 201, map[string]any{"node": n, "token": n.Token})
}

func (s *Server) handleUpdateNode(w http.ResponseWriter, r *http.Request) {
	id, ok := idFrom(r)
	if !ok {
		writeErr(w, 400, "无效的节点 ID")
		return
	}
	cur, err := s.store.GetNode(id)
	if err != nil {
		writeErr(w, 404, "节点不存在")
		return
	}
	before, _ := json.Marshal(cur)
	var req nodeReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	if strings.TrimSpace(req.Name) != "" {
		cur.Name = strings.TrimSpace(req.Name)
	}
	if strings.TrimSpace(req.Address) != "" {
		cur.Address = strings.TrimSpace(req.Address)
	}
	if req.Port != 0 {
		cur.Port = req.Port
	}
	if req.Transport != "" {
		cur.Transport = req.Transport
	}
	if req.Security != "" {
		cur.Security = req.Security
	}
	if req.SNI != "" {
		cur.SNI = req.SNI
	}
	if req.Dest != "" {
		cur.Dest = req.Dest
	}
	if req.Path != "" {
		cur.Path = req.Path
	}
	if req.Flow != "" {
		cur.Flow = req.Flow
	}
	if req.CertPEM != "" {
		cur.CertPEM = req.CertPEM
	}
	if req.KeyPEM != "" {
		cur.KeyPEM = req.KeyPEM
	}
	cur.Note = req.Note
	if req.Enabled != nil {
		cur.Enabled = *req.Enabled
	}
	if cur.Security == "reality" && cur.PrivateKey == "" {
		priv, pub, err := xrayconf.GenerateRealityKeys()
		if err != nil {
			writeErr(w, 500, "生成 Reality 密钥失败")
			return
		}
		cur.PrivateKey, cur.PublicKey = priv, pub
		cur.ShortID = xrayconf.RandomShortID()
	}
	if err := s.store.UpdateNode(cur); err != nil {
		writeErr(w, 400, "更新节点失败："+err.Error())
		return
	}
	after, _ := json.Marshal(cur)
	if string(before) != string(after) {
		_ = s.store.BumpNodeVersion(id)
	}
	n, _ := s.store.GetNode(id)
	writeJSON(w, 200, map[string]any{"node": n})
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	id, ok := idFrom(r)
	if !ok {
		writeErr(w, 400, "无效的节点 ID")
		return
	}
	if err := s.store.DeleteNode(id); err != nil {
		writeErr(w, 500, "删除节点失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleRotateToken(w http.ResponseWriter, r *http.Request) {
	id, ok := idFrom(r)
	if !ok {
		writeErr(w, 400, "无效的节点 ID")
		return
	}
	tok, err := s.store.RotateNodeToken(id)
	if err != nil {
		writeErr(w, 500, "重置密钥失败")
		return
	}
	writeJSON(w, 200, map[string]any{"token": tok})
}

func (s *Server) handleRegenNode(w http.ResponseWriter, r *http.Request) {
	id, ok := idFrom(r)
	if !ok {
		writeErr(w, 400, "无效的节点 ID")
		return
	}
	n, err := s.store.GetNode(id)
	if err != nil {
		writeErr(w, 404, "节点不存在")
		return
	}
	switch n.Security {
	case "reality":
		priv, pub, err := xrayconf.GenerateRealityKeys()
		if err != nil {
			writeErr(w, 500, "生成密钥失败")
			return
		}
		n.PrivateKey, n.PublicKey = priv, pub
		n.ShortID = xrayconf.RandomShortID()
	case "tls":
		n.Path = xrayconf.RandomPath()
	}
	if err := s.store.UpdateNode(n); err != nil {
		writeErr(w, 500, "更新节点失败")
		return
	}
	_ = s.store.BumpNodeVersion(id)
	n, _ = s.store.GetNode(id)
	writeJSON(w, 200, map[string]any{"node": n})
}

func (s *Server) handleNodeConfig(w http.ResponseWriter, r *http.Request) {
	id, ok := idFrom(r)
	if !ok {
		writeErr(w, 400, "无效的节点 ID")
		return
	}
	n, err := s.store.GetNode(id)
	if err != nil {
		writeErr(w, 404, "节点不存在")
		return
	}
	users, _ := s.store.ActiveUsers()
	res, err := xrayconf.Build(n, users)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(200)
	_, _ = w.Write(res.Config)
}

// ---------- 用户 ----------

type userReq struct {
	Name       string `json:"name"`
	Note       string `json:"note"`
	QuotaBytes int64  `json:"quota_bytes"`
	ExpiresAt  int64  `json:"expires_at"`
	Enabled    *bool  `json:"enabled"`
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers(r.URL.Query().Get("q"))
	if err != nil {
		writeErr(w, 500, "读取用户失败")
		return
	}
	writeJSON(w, 200, map[string]any{"users": users})
}

func (s *Server) handleGetUser(w http.ResponseWriter, r *http.Request) {
	id, ok := idFrom(r)
	if !ok {
		writeErr(w, 400, "无效的用户 ID")
		return
	}
	u, err := s.store.GetUser(id)
	if err != nil {
		writeErr(w, 404, "用户不存在")
		return
	}
	writeJSON(w, 200, map[string]any{"user": u})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req userReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeErr(w, 400, "用户名不能为空")
		return
	}
	u := &store.User{
		Name: req.Name, Note: req.Note, QuotaBytes: req.QuotaBytes, ExpiresAt: req.ExpiresAt,
		Enabled: true, UUID: store.NewUserUUID(), SubToken: store.NewSubToken(),
	}
	if req.Enabled != nil {
		u.Enabled = *req.Enabled
	}
	if err := s.store.CreateUser(u); err != nil {
		writeErr(w, 400, "创建用户失败："+err.Error())
		return
	}
	s.bumpAllNodes()
	u, _ = s.store.GetUser(u.ID)
	writeJSON(w, 201, map[string]any{"user": u})
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, ok := idFrom(r)
	if !ok {
		writeErr(w, 400, "无效的用户 ID")
		return
	}
	u, err := s.store.GetUser(id)
	if err != nil {
		writeErr(w, 404, "用户不存在")
		return
	}
	var req userReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	if strings.TrimSpace(req.Name) != "" {
		u.Name = strings.TrimSpace(req.Name)
	}
	u.Note = req.Note
	u.QuotaBytes = req.QuotaBytes
	u.ExpiresAt = req.ExpiresAt
	if req.Enabled != nil {
		u.Enabled = *req.Enabled
	}
	if err := s.store.UpdateUser(u); err != nil {
		writeErr(w, 400, "更新用户失败")
		return
	}
	s.bumpAllNodes()
	writeJSON(w, 200, map[string]any{"user": u})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := idFrom(r)
	if !ok {
		writeErr(w, 400, "无效的用户 ID")
		return
	}
	if err := s.store.DeleteUser(id); err != nil {
		writeErr(w, 500, "删除用户失败")
		return
	}
	s.store.DeleteUserUsage(id)
	s.bumpAllNodes()
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleResetUsage(w http.ResponseWriter, r *http.Request) {
	id, ok := idFrom(r)
	if !ok {
		writeErr(w, 400, "无效的用户 ID")
		return
	}
	if err := s.store.ResetUserUsage(id); err != nil {
		writeErr(w, 500, "重置流量失败")
		return
	}
	s.bumpAllNodes()
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) bumpAllNodes() {
	nodes, err := s.store.ListNodes()
	if err != nil {
		return
	}
	for _, n := range nodes {
		_ = s.store.BumpNodeVersion(n.ID)
	}
}

// ---------- 订阅 ----------

type subLink struct {
	Node   string `json:"node"`
	Link   string `json:"link"`
	Status string `json:"status"`
}

func (s *Server) subscriptionLinks(u *store.User) ([]subLink, []*store.Node) {
	nodes, _ := s.store.ListNodes()
	links := make([]subLink, 0, len(nodes))
	enabled := make([]*store.Node, 0, len(nodes))
	for _, n := range nodes {
		if !n.Enabled {
			continue
		}
		enabled = append(enabled, n)
		link := xrayconf.ShareLink(n, u)
		status := "ok"
		if link == "" {
			status = "地址未填写"
		}
		links = append(links, subLink{Node: n.Name, Link: link, Status: status})
	}
	return links, enabled
}

func (s *Server) subBaseURL(r *http.Request) string {
	base := strings.TrimRight(s.store.GetSetting("sub_base_url", ""), "/")
	if base != "" {
		return base
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
		scheme = p
	}
	return scheme + "://" + r.Host
}

func (s *Server) handleUserSubscription(w http.ResponseWriter, r *http.Request) {
	id, ok := idFrom(r)
	if !ok {
		writeErr(w, 400, "无效的用户 ID")
		return
	}
	u, err := s.store.GetUser(id)
	if err != nil {
		writeErr(w, 404, "用户不存在")
		return
	}
	links, _ := s.subscriptionLinks(u)
	writeJSON(w, 200, map[string]any{
		"user":    u,
		"links":   links,
		"sub_url": s.subBaseURL(r) + "/sub/" + u.SubToken,
	})
}

func (s *Server) handleSubscribe(w http.ResponseWriter, r *http.Request) {
	tok := r.PathValue("token")
	if tok == "" {
		http.NotFound(w, r)
		return
	}
	u, err := s.store.GetUserBySubToken(tok)
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(404)
		_, _ = w.Write([]byte("用户不存在\n"))
		return
	}
	if !u.Enabled {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(403)
		_, _ = w.Write([]byte("账号已被禁用\n"))
		return
	}
	if u.ExpiresAt > 0 && u.ExpiresAt <= time.Now().Unix() {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(403)
		_, _ = w.Write([]byte("账号已到期\n"))
		return
	}
	if u.QuotaBytes > 0 && u.UsedUp+u.UsedDown >= u.QuotaBytes {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(403)
		_, _ = w.Write([]byte("流量已用尽\n"))
		return
	}
	links, _ := s.subscriptionLinks(u)
	var b strings.Builder
	for _, l := range links {
		if l.Link != "" {
			b.WriteString(l.Link)
			b.WriteString("\n")
		}
	}
	out := base64.StdEncoding.EncodeToString([]byte(b.String()))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Profile-Title", "base64:"+base64.StdEncoding.EncodeToString([]byte("xpanel")))
	w.Header().Set("Subscription-Userinfo", subUserinfo(u))
	w.WriteHeader(200)
	_, _ = w.Write([]byte(out))
}

func subUserinfo(u *store.User) string {
	total := u.QuotaBytes
	if total <= 0 {
		total = 0
	}
	return "upload=" + strconv.FormatInt(u.UsedUp, 10) +
		"; download=" + strconv.FormatInt(u.UsedDown, 10) +
		"; total=" + strconv.FormatInt(total, 10)
}

// ---------- 设置 ----------

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"settings": s.store.AllSettings(),
		"username": s.store.AdminUsername(),
	})
}

type settingsReq struct {
	PanelName       string `json:"panel_name"`
	SubBaseURL      string `json:"sub_base_url"`
	SyncIntervalSec int    `json:"sync_interval_sec"`
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req settingsReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	if strings.TrimSpace(req.PanelName) != "" {
		_ = s.store.SetSetting("panel_name", strings.TrimSpace(req.PanelName))
	}
	_ = s.store.SetSetting("sub_base_url", strings.TrimSpace(req.SubBaseURL))
	if req.SyncIntervalSec >= 5 && req.SyncIntervalSec <= 300 {
		_ = s.store.SetSetting("sync_interval", strconv.Itoa(req.SyncIntervalSec))
	}
	writeJSON(w, 200, map[string]any{"ok": true, "settings": s.store.AllSettings()})
}

type passwordReq struct {
	Old string `json:"old"`
	New string `json:"new"`
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var req passwordReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	if len(req.New) < 8 {
		writeErr(w, 400, "新密码至少 8 位")
		return
	}
	if err := s.store.CheckAdmin(s.store.AdminUsername(), req.Old); err != nil {
		writeErr(w, 403, "原密码不正确")
		return
	}
	if err := s.store.CreateAdmin(s.store.AdminUsername(), req.New); err != nil {
		writeErr(w, 500, "修改密码失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- 面板维护 ----------

func (s *Server) handleMoveNode(w http.ResponseWriter, r *http.Request) {
	id, ok := idFrom(r)
	if !ok {
		writeErr(w, 400, "无效的节点 ID")
		return
	}
	var req struct {
		Dir string `json:"dir"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	if req.Dir != "up" && req.Dir != "down" {
		writeErr(w, 400, "dir 只能是 up 或 down")
		return
	}
	if err := s.store.MoveNode(id, req.Dir); err != nil {
		writeErr(w, 400, "调整排序失败："+err.Error())
		return
	}
	nodes, _ := s.store.ListNodes()
	writeJSON(w, 200, map[string]any{"nodes": nodes})
}

func (s *Server) handleBulkUsers(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs    []int64 `json:"ids"`
		Action string  `json:"action"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	if len(req.IDs) == 0 {
		writeErr(w, 400, "请选择用户")
		return
	}
	if len(req.IDs) > 500 {
		writeErr(w, 400, "一次最多操作 500 个用户")
		return
	}
	done := 0
	bump := false
	for _, id := range req.IDs {
		u, err := s.store.GetUser(id)
		if err != nil {
			continue
		}
		switch req.Action {
		case "enable":
			if u.Enabled {
				continue
			}
			u.Enabled = true
			if err := s.store.UpdateUser(u); err != nil {
				continue
			}
			bump = true
		case "disable":
			if !u.Enabled {
				continue
			}
			u.Enabled = false
			if err := s.store.UpdateUser(u); err != nil {
				continue
			}
			bump = true
		case "reset":
			if err := s.store.ResetUserUsage(id); err != nil {
				continue
			}
		case "delete":
			if err := s.store.DeleteUser(id); err != nil {
				continue
			}
			s.store.DeleteUserUsage(id)
			bump = true
		default:
			writeErr(w, 400, "不支持的操作")
			return
		}
		done++
	}
	if bump {
		s.bumpAllNodes()
	}
	writeJSON(w, 200, map[string]any{"ok": true, "count": done})
}

func (s *Server) handleRenameAdmin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	name := strings.TrimSpace(req.Username)
	if len(name) < 2 || len(name) > 32 {
		writeErr(w, 400, "用户名长度需在 2-32 位")
		return
	}
	if err := s.store.UpdateAdminUsername(name); err != nil {
		writeErr(w, 500, "修改用户名失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "username": name})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	dbPath := filepath.Join(s.dataDir, "xpanel.db")
	var dbSize int64
	if fi, err := os.Stat(dbPath); err == nil {
		dbSize = fi.Size()
	}
	total, enabled, _ := s.store.CountUsers()
	nodes, _ := s.store.ListNodes()
	up, down := s.store.TotalUsage()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	writeJSON(w, 200, map[string]any{
		"version":      s.version,
		"started_at":   s.started.Unix(),
		"uptime_secs":  int64(time.Since(s.started).Seconds()),
		"db_path":      dbPath,
		"db_size":      dbSize,
		"users":        total,
		"users_on":     enabled,
		"nodes":        len(nodes),
		"traffic_up":   up,
		"traffic_down": down,
		"goroutines":   runtime.NumGoroutine(),
		"mem_alloc":    mem.Alloc,
		"go_version":   runtime.Version(),
		"admin":        s.store.AdminUsername(),
	})
}

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	tmp := filepath.Join(s.dataDir, ".backup.db")
	_ = os.Remove(tmp)
	if _, err := s.store.DB().Exec(`VACUUM INTO '` + strings.ReplaceAll(tmp, "'", "''") + `'`); err != nil {
		writeErr(w, 500, "导出备份失败："+err.Error())
		return
	}
	defer os.Remove(tmp)
	fi, err := os.Stat(tmp)
	if err != nil {
		writeErr(w, 500, "备份文件不存在")
		return
	}
	f, err := os.Open(tmp)
	if err != nil {
		writeErr(w, 500, "读取备份失败")
		return
	}
	defer f.Close()
	name := "xpanel-" + time.Now().Format("20060102-150405") + ".db"
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
	_, _ = io.Copy(w, f)
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 128<<20))
	if err != nil {
		writeErr(w, 400, "读取上传内容失败")
		return
	}
	if len(body) < 512 || string(body[:16]) != "SQLite format 3\x00" {
		writeErr(w, 400, "不是有效的 SQLite 备份文件")
		return
	}
	tmp := filepath.Join(s.dataDir, ".restore.db")
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		writeErr(w, 500, "保存备份失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "restart": true})
	go func() {
		time.Sleep(500 * time.Millisecond)
		log.Println("应用数据库恢复，进程退出等待重启…")
		os.Exit(1)
	}()
}

// ---------- agent ----------

type agentUserStat struct {
	ID   string `json:"id"`
	Up   int64  `json:"up"`
	Down int64  `json:"down"`
}

type agentSyncReq struct {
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
	Users          []agentUserStat `json:"users"`
}

func (s *Server) handleAgentSync(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get("X-Node-Token")
	n, err := s.store.GetNodeByToken(token)
	if err != nil {
		writeErr(w, 401, "invalid node token")
		return
	}
	var req agentSyncReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, "bad request")
		return
	}

	// 1. 处理每用户累计流量，换算成增量并落库
	overQuota := s.applyUserUsage(n.ID, req.Users)

	// 2. 节点自身累计流量
	nodeUpDelta := int64(0)
	nodeDownDelta := int64(0)
	// 首次接入只记基线，不把机器开机以来的流量算进今天
	if n.LastSeen > 0 {
		if req.NetUp >= n.LastNetUp {
			nodeUpDelta = req.NetUp - n.LastNetUp
		} else {
			nodeUpDelta = req.NetUp
		}
		if req.NetDown >= n.LastNetDown {
			nodeDownDelta = req.NetDown - n.LastNetDown
		} else {
			nodeDownDelta = req.NetDown
		}
	}
	s.store.AddDailyUsage(n.ID, 0, nodeUpDelta, nodeDownDelta)

	status := store.StatusOnline
	if err := s.store.MarkNodeSeen(n.ID, req.AppliedVersion, req.AgentVersion, req.XrayVersion,
		req.Hostname, req.OS, req.Arch, req.CPUPct, req.MemPct, req.UptimeSecs,
		req.NetUp, req.NetDown, status, req.Error); err != nil {
		log.Printf("mark node seen: %v", err)
	}

	// 3. 超出配额的用户要立即从配置里摘掉
	if overQuota {
		s.bumpAllNodes()
	}

	// 4. 生成最新期望配置
	n, err = s.store.GetNode(n.ID)
	if err != nil {
		writeErr(w, 500, "node disappeared")
		return
	}
	resp := map[string]any{
		"config_version": n.ConfigVersion,
		"sync_interval":  s.syncInterval(),
		"node_name":      n.Name,
	}
	if n.Enabled {
		users, _ := s.store.ActiveUsers()
		built, err := xrayconf.Build(n, users)
		if err != nil {
			resp["config_error"] = err.Error()
		} else {
			resp["config"] = built.Config
			resp["files"] = built.Files
			sum := sha256.Sum256(built.Config)
			resp["config_hash"] = hex.EncodeToString(sum[:8])
		}
	} else {
		resp["disabled"] = true
	}
	writeJSON(w, 200, resp)
}

func (s *Server) syncInterval() int {
	v := s.store.GetSetting("sync_interval", "10")
	if n, err := strconv.Atoi(v); err == nil && n >= 5 && n <= 300 {
		return n
	}
	return 10
}

// applyUserUsage 把 agent 上报的累计值换算成增量并写库，返回是否有用户刚超配额。
func (s *Server) applyUserUsage(nodeID int64, stats []agentUserStat) bool {
	overQuota := false
	for _, st := range stats {
		u, err := s.store.GetUserByUUID(st.ID)
		if err != nil {
			continue
		}
		prevUp, prevDown, ok := s.store.GetUserCounter(nodeID, u.ID)
		var du, dd int64
		if ok {
			du, dd = st.Up-prevUp, st.Down-prevDown
			if du < 0 {
				du = st.Up
			}
			if dd < 0 {
				dd = st.Down
			}
		} else {
			du, dd = st.Up, st.Down
		}
		if du < 0 {
			du = 0
		}
		if dd < 0 {
			dd = 0
		}
		s.store.SetUserCounter(nodeID, u.ID, st.Up, st.Down)
		if du == 0 && dd == 0 {
			continue
		}
		s.store.AddUserUsage(u.ID, du, dd)
		s.store.AddDailyUsage(nodeID, u.ID, du, dd)
		if u.QuotaBytes > 0 && u.UsedUp+u.UsedDown < u.QuotaBytes &&
			u.UsedUp+du+u.UsedDown+dd >= u.QuotaBytes {
			overQuota = true
		}
	}
	return overQuota
}

// MarkOffline 定期把失联节点标离线。
func (s *Server) MarkOffline() error {
	return s.store.MarkNodesOffline(int64(agentTimeout / time.Second))
}

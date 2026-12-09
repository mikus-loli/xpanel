// Package store 是 xpanel 的持久层：SQLite（纯 Go 驱动，无 cgo）。
package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	_ "modernc.org/sqlite"
)

const (
	StatusNever   = "never"
	StatusOnline  = "online"
	StatusOffline = "offline"
)

type Store struct {
	db *sql.DB
}

func Open(path string) (*Store, error) {
	dsn := "file:" + path +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	s.purgeOrphanUsage()
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// purgeOrphanUsage 清理已删除用户残留的流量行，避免仪表盘出现幽灵流量。
func (s *Store) purgeOrphanUsage() {
	_, _ = s.db.Exec(`DELETE FROM usage_daily WHERE user_id > 0 AND user_id NOT IN (SELECT id FROM users)`)
	_, _ = s.db.Exec(`DELETE FROM user_counters WHERE user_id NOT IN (SELECT id FROM users)`)
}

// DB 暴露底层连接，供少量需要自定义 SQL 的场景使用。
func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS settings (
			key   TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS admins (
			id            INTEGER PRIMARY KEY CHECK (id = 1),
			username      TEXT NOT NULL,
			password_hash TEXT NOT NULL,
			created_at    INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS sessions (
			token      TEXT PRIMARY KEY,
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL,
			ua         TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS nodes (
			id              INTEGER PRIMARY KEY AUTOINCREMENT,
			name            TEXT NOT NULL UNIQUE,
			address         TEXT NOT NULL,
			port            INTEGER NOT NULL,
			transport       TEXT NOT NULL DEFAULT 'tcp',
			security        TEXT NOT NULL DEFAULT 'reality',
			sni             TEXT NOT NULL DEFAULT '',
			dest            TEXT NOT NULL DEFAULT '',
			path            TEXT NOT NULL DEFAULT '',
			private_key     TEXT NOT NULL DEFAULT '',
			public_key      TEXT NOT NULL DEFAULT '',
			short_id        TEXT NOT NULL DEFAULT '',
			flow            TEXT NOT NULL DEFAULT 'xtls-rprx-vision',
			cert_pem        TEXT NOT NULL DEFAULT '',
			key_pem         TEXT NOT NULL DEFAULT '',
			token           TEXT NOT NULL UNIQUE,
			enabled         INTEGER NOT NULL DEFAULT 1,
			config_version  INTEGER NOT NULL DEFAULT 0,
			applied_version INTEGER NOT NULL DEFAULT 0,
			status          TEXT NOT NULL DEFAULT 'never',
			last_seen       INTEGER NOT NULL DEFAULT 0,
			hostname        TEXT NOT NULL DEFAULT '',
			os              TEXT NOT NULL DEFAULT '',
			arch            TEXT NOT NULL DEFAULT '',
			agent_version   TEXT NOT NULL DEFAULT '',
			xray_version    TEXT NOT NULL DEFAULT '',
			cpu_pct         REAL NOT NULL DEFAULT 0,
			mem_pct         REAL NOT NULL DEFAULT 0,
			uptime_secs     INTEGER NOT NULL DEFAULT 0,
			net_up          INTEGER NOT NULL DEFAULT 0,
			net_down        INTEGER NOT NULL DEFAULT 0,
			last_net_up     INTEGER NOT NULL DEFAULT 0,
			last_net_down   INTEGER NOT NULL DEFAULT 0,
			error           TEXT NOT NULL DEFAULT '',
			note            TEXT NOT NULL DEFAULT '',
			created_at      INTEGER NOT NULL,
			sort_order      INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS users (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			name        TEXT NOT NULL,
			uuid        TEXT NOT NULL UNIQUE,
			enabled     INTEGER NOT NULL DEFAULT 1,
			quota_bytes INTEGER NOT NULL DEFAULT 0,
			used_up     INTEGER NOT NULL DEFAULT 0,
			used_down   INTEGER NOT NULL DEFAULT 0,
			expires_at  INTEGER NOT NULL DEFAULT 0,
			sub_token   TEXT NOT NULL UNIQUE,
			note        TEXT NOT NULL DEFAULT '',
			created_at  INTEGER NOT NULL,
			last_seen   INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS user_counters (
			node_id  INTEGER NOT NULL,
			user_id  INTEGER NOT NULL,
			up       INTEGER NOT NULL DEFAULT 0,
			down     INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (node_id, user_id)
		)`,
		`CREATE TABLE IF NOT EXISTS usage_daily (
			day     TEXT NOT NULL,
			node_id INTEGER NOT NULL,
			user_id INTEGER NOT NULL,
			up      INTEGER NOT NULL DEFAULT 0,
			down    INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (day, node_id, user_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_usage_user ON usage_daily(user_id, day)`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	// 旧库补 sort_order 列，并按 id 初始化顺序。
	hasSort := false
	rows, err := s.db.Query(`PRAGMA table_info(nodes)`)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return fmt.Errorf("migrate: %w", err)
		}
		if name == "sort_order" {
			hasSort = true
		}
	}
	rows.Close()
	if !hasSort {
		if _, err := s.db.Exec(`ALTER TABLE nodes ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	if _, err := s.db.Exec(`UPDATE nodes SET sort_order = id WHERE sort_order = 0`); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

func now() int64 { return time.Now().Unix() }

func randToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// ---------- settings ----------

func (s *Store) GetSetting(key, def string) string {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if err != nil {
		return def
	}
	return v
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func (s *Store) AllSettings() map[string]string {
	out := map[string]string{}
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if rows.Scan(&k, &v) == nil {
			out[k] = v
		}
	}
	return out
}

// ---------- admin / sessions ----------

var ErrBadCredentials = errors.New("用户名或密码不正确")

func (s *Store) AdminExists() bool {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM admins`).Scan(&n)
	return n > 0
}

func (s *Store) CreateAdmin(username, password string) error {
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO admins(id, username, password_hash, created_at) VALUES(1, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET username = excluded.username, password_hash = excluded.password_hash`,
		username, string(h), now())
	return err
}

func (s *Store) CheckAdmin(username, password string) error {
	var u, h string
	if err := s.db.QueryRow(`SELECT username, password_hash FROM admins WHERE id = 1`).Scan(&u, &h); err != nil {
		return ErrBadCredentials
	}
	if subtleEqual(u, username) != nil {
		return ErrBadCredentials
	}
	if bcrypt.CompareHashAndPassword([]byte(h), []byte(password)) != nil {
		return ErrBadCredentials
	}
	return nil
}

func subtleEqual(a, b string) error {
	if len(a) != len(b) {
		return errors.New("mismatch")
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	if v != 0 {
		return errors.New("mismatch")
	}
	return nil
}

func (s *Store) AdminUsername() string {
	var u string
	if err := s.db.QueryRow(`SELECT username FROM admins WHERE id = 1`).Scan(&u); err != nil {
		return ""
	}
	return u
}

func (s *Store) UpdateAdminUsername(username string) error {
	_, err := s.db.Exec(`UPDATE admins SET username = ? WHERE id = 1`, username)
	return err
}

func (s *Store) CreateSession(ttl time.Duration, ua string) (string, error) {
	tok := randToken(32)
	_, err := s.db.Exec(`INSERT INTO sessions(token, created_at, expires_at, ua) VALUES(?, ?, ?, ?)`,
		tok, now(), time.Now().Add(ttl).Unix(), ua)
	return tok, err
}

func (s *Store) ValidSession(token string) bool {
	if token == "" {
		return false
	}
	var exp int64
	if err := s.db.QueryRow(`SELECT expires_at FROM sessions WHERE token = ?`, token).Scan(&exp); err != nil {
		return false
	}
	return exp > now()
}

func (s *Store) DeleteSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token = ?`, token)
	return err
}

func (s *Store) CleanupSessions() {
	_, _ = s.db.Exec(`DELETE FROM sessions WHERE expires_at < ?`, now())
}

// ---------- nodes ----------

type Node struct {
	ID             int64   `json:"id"`
	Name           string  `json:"name"`
	Address        string  `json:"address"`
	Port           int     `json:"port"`
	Transport      string  `json:"transport"`
	Security       string  `json:"security"`
	SNI            string  `json:"sni"`
	Dest           string  `json:"dest"`
	Path           string  `json:"path"`
	PrivateKey     string  `json:"-"`
	PublicKey      string  `json:"public_key"`
	ShortID        string  `json:"short_id"`
	Flow           string  `json:"flow"`
	CertPEM        string  `json:"-"`
	KeyPEM         string  `json:"-"`
	Token          string  `json:"-"`
	Enabled        bool    `json:"enabled"`
	ConfigVersion  int64   `json:"config_version"`
	AppliedVersion int64   `json:"applied_version"`
	Status         string  `json:"status"`
	LastSeen       int64   `json:"last_seen"`
	Hostname       string  `json:"hostname"`
	OS             string  `json:"os"`
	Arch           string  `json:"arch"`
	AgentVersion   string  `json:"agent_version"`
	XrayVersion    string  `json:"xray_version"`
	CPUPct         float64 `json:"cpu_pct"`
	MemPct         float64 `json:"mem_pct"`
	UptimeSecs     int64   `json:"uptime_secs"`
	NetUp          int64   `json:"net_up"`
	NetDown        int64   `json:"net_down"`
	LastNetUp      int64   `json:"-"`
	LastNetDown    int64   `json:"-"`
	Error          string  `json:"error"`
	Note           string  `json:"note"`
	CreatedAt      int64   `json:"created_at"`
	SortOrder      int64   `json:"sort_order"`
}

const nodeCols = `id, name, address, port, transport, security, sni, dest, path, private_key, public_key,
	short_id, flow, cert_pem, key_pem, token, enabled, config_version, applied_version, status,
	last_seen, hostname, os, arch, agent_version, xray_version, cpu_pct, mem_pct, uptime_secs,
	net_up, net_down, last_net_up, last_net_down, error, note, created_at, sort_order`

func scanNode(sc interface{ Scan(...any) error }) (*Node, error) {
	n := &Node{}
	err := sc.Scan(&n.ID, &n.Name, &n.Address, &n.Port, &n.Transport, &n.Security, &n.SNI, &n.Dest,
		&n.Path, &n.PrivateKey, &n.PublicKey, &n.ShortID, &n.Flow, &n.CertPEM, &n.KeyPEM, &n.Token,
		&n.Enabled, &n.ConfigVersion, &n.AppliedVersion, &n.Status, &n.LastSeen, &n.Hostname,
		&n.OS, &n.Arch, &n.AgentVersion, &n.XrayVersion, &n.CPUPct, &n.MemPct, &n.UptimeSecs,
		&n.NetUp, &n.NetDown, &n.LastNetUp, &n.LastNetDown, &n.Error, &n.Note, &n.CreatedAt, &n.SortOrder)
	if err != nil {
		return nil, err
	}
	return n, nil
}

func (s *Store) ListNodes() ([]*Node, error) {
	rows, err := s.db.Query(`SELECT ` + nodeCols + ` FROM nodes ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Node
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) GetNode(id int64) (*Node, error) {
	return scanNode(s.db.QueryRow(`SELECT `+nodeCols+` FROM nodes WHERE id = ?`, id))
}

func (s *Store) GetNodeByToken(token string) (*Node, error) {
	if token == "" {
		return nil, errors.New("empty token")
	}
	return scanNode(s.db.QueryRow(`SELECT `+nodeCols+` FROM nodes WHERE token = ?`, token))
}

func NewNodeToken() string { return "xpn_" + randToken(32) }

func (s *Store) CreateNode(n *Node) error {
	n.Token = NewNodeToken()
	if n.Status == "" {
		n.Status = StatusNever
	}
	var maxSort int64
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(sort_order), 0) FROM nodes`).Scan(&maxSort)
	n.SortOrder = maxSort + 1
	res, err := s.db.Exec(`INSERT INTO nodes(name, address, port, transport, security, sni, dest, path,
		private_key, public_key, short_id, flow, cert_pem, key_pem, token, enabled, config_version,
		applied_version, status, created_at, note, sort_order)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		n.Name, n.Address, n.Port, n.Transport, n.Security, n.SNI, n.Dest, n.Path,
		n.PrivateKey, n.PublicKey, n.ShortID, n.Flow, n.CertPEM, n.KeyPEM, n.Token, n.Enabled,
		n.ConfigVersion, n.AppliedVersion, n.Status, now(), n.Note, n.SortOrder)
	if err != nil {
		return err
	}
	n.ID, _ = res.LastInsertId()
	n.CreatedAt = now()
	return nil
}

func (s *Store) UpdateNode(n *Node) error {
	_, err := s.db.Exec(`UPDATE nodes SET name=?, address=?, port=?, transport=?, security=?, sni=?,
		dest=?, path=?, private_key=?, public_key=?, short_id=?, flow=?, cert_pem=?, key_pem=?,
		enabled=?, config_version=?, note=? WHERE id=?`,
		n.Name, n.Address, n.Port, n.Transport, n.Security, n.SNI, n.Dest, n.Path, n.PrivateKey,
		n.PublicKey, n.ShortID, n.Flow, n.CertPEM, n.KeyPEM, n.Enabled, n.ConfigVersion, n.Note, n.ID)
	return err
}

func (s *Store) DeleteNode(id int64) error {
	_, err := s.db.Exec(`DELETE FROM nodes WHERE id = ?`, id)
	return err
}

// MoveNode 按 dir（up/down）调整节点在列表中的排序。
func (s *Store) MoveNode(id int64, dir string) error {
	rows, err := s.db.Query(`SELECT id, sort_order FROM nodes ORDER BY sort_order, id`)
	if err != nil {
		return err
	}
	type pair struct{ id, sort int64 }
	var list []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.id, &p.sort); err != nil {
			rows.Close()
			return err
		}
		list = append(list, p)
	}
	rows.Close()
	idx := -1
	for i, p := range list {
		if p.id == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return errors.New("节点不存在")
	}
	swap := idx - 1
	if dir == "down" {
		swap = idx + 1
	}
	if swap < 0 || swap >= len(list) {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE nodes SET sort_order = ? WHERE id = ?`, list[swap].sort, list[idx].id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE nodes SET sort_order = ? WHERE id = ?`, list[idx].sort, list[swap].id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RotateNodeToken(id int64) (string, error) {
	tok := NewNodeToken()
	_, err := s.db.Exec(`UPDATE nodes SET token = ?, status='never', applied_version=0 WHERE id = ?`, tok, id)
	return tok, err
}

func (s *Store) BumpNodeVersion(id int64) error {
	_, err := s.db.Exec(`UPDATE nodes SET config_version = config_version + 1 WHERE id = ?`, id)
	return err
}

func (s *Store) MarkNodeSeen(id int64, applied int64, agentVersion, xrayVersion, hostname, os, arch string,
	cpu, mem float64, uptime int64, netUp, netDown int64, status, lastErr string) error {
	_, err := s.db.Exec(`UPDATE nodes SET last_seen=?, status=?, applied_version=?, agent_version=?,
		xray_version=?, hostname=?, os=?, arch=?, cpu_pct=?, mem_pct=?, uptime_secs=?, net_up=?, net_down=?,
		last_net_up=?, last_net_down=?,
		error=? WHERE id=?`,
		now(), status, applied, agentVersion, xrayVersion, hostname, os, arch, cpu, mem, uptime,
		netUp, netDown, netUp, netDown, lastErr, id)
	return err
}

// MarkNodesOffline 将在阈值内没有心跳的在线节点标为离线。
func (s *Store) MarkNodesOffline(threshold int64) error {
	cutoff := now() - threshold
	_, err := s.db.Exec(`UPDATE nodes SET status = ? WHERE status = ? AND last_seen < ?`,
		StatusOffline, StatusOnline, cutoff)
	return err
}

// ---------- users ----------

type User struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	UUID       string `json:"uuid"`
	Enabled    bool   `json:"enabled"`
	QuotaBytes int64  `json:"quota_bytes"`
	UsedUp     int64  `json:"used_up"`
	UsedDown   int64  `json:"used_down"`
	ExpiresAt  int64  `json:"expires_at"`
	SubToken   string `json:"sub_token"`
	Note       string `json:"note"`
	CreatedAt  int64  `json:"created_at"`
	LastSeen   int64  `json:"last_seen"`
}

const userCols = `id, name, uuid, enabled, quota_bytes, used_up, used_down, expires_at, sub_token,
	note, created_at, last_seen`

func scanUser(sc interface{ Scan(...any) error }) (*User, error) {
	u := &User{}
	err := sc.Scan(&u.ID, &u.Name, &u.UUID, &u.Enabled, &u.QuotaBytes, &u.UsedUp, &u.UsedDown,
		&u.ExpiresAt, &u.SubToken, &u.Note, &u.CreatedAt, &u.LastSeen)
	if err != nil {
		return nil, err
	}
	return u, nil
}

func (s *Store) ListUsers(query string) ([]*User, error) {
	sqlStr := `SELECT ` + userCols + ` FROM users`
	var args []any
	if q := strings.TrimSpace(query); q != "" {
		sqlStr += ` WHERE name LIKE ? OR note LIKE ?`
		args = append(args, "%"+q+"%", "%"+q+"%")
	}
	sqlStr += ` ORDER BY id DESC`
	rows, err := s.db.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) GetUser(id int64) (*User, error) {
	return scanUser(s.db.QueryRow(`SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

func (s *Store) GetUserBySubToken(tok string) (*User, error) {
	return scanUser(s.db.QueryRow(`SELECT `+userCols+` FROM users WHERE sub_token = ?`, tok))
}

func (s *Store) GetUserByUUID(uuid string) (*User, error) {
	return scanUser(s.db.QueryRow(`SELECT `+userCols+` FROM users WHERE uuid = ?`, uuid))
}

func NewUserUUID() string { return uuidV4() }
func NewSubToken() string { return randToken(18) }

func (s *Store) CreateUser(u *User) error {
	if u.UUID == "" {
		u.UUID = uuidV4()
	}
	if u.SubToken == "" {
		u.SubToken = randToken(18)
	}
	res, err := s.db.Exec(`INSERT INTO users(name, uuid, enabled, quota_bytes, used_up, used_down,
		expires_at, sub_token, note, created_at) VALUES(?,?,?,?,0,0,?,?,?,?)`,
		u.Name, u.UUID, u.Enabled, u.QuotaBytes, u.ExpiresAt, u.SubToken, u.Note, now())
	if err != nil {
		return err
	}
	u.ID, _ = res.LastInsertId()
	u.CreatedAt = now()
	return nil
}

func (s *Store) UpdateUser(u *User) error {
	_, err := s.db.Exec(`UPDATE users SET name=?, enabled=?, quota_bytes=?, expires_at=?, note=? WHERE id=?`,
		u.Name, u.Enabled, u.QuotaBytes, u.ExpiresAt, u.Note, u.ID)
	return err
}

func (s *Store) DeleteUserUsage(id int64) {
	_, _ = s.db.Exec(`DELETE FROM usage_daily WHERE user_id = ?`, id)
	_, _ = s.db.Exec(`DELETE FROM user_counters WHERE user_id = ?`, id)
}

func (s *Store) DeleteUser(id int64) error {
	_, err := s.db.Exec(`DELETE FROM users WHERE id = ?`, id)
	_, _ = s.db.Exec(`DELETE FROM user_counters WHERE user_id = ?`, id)
	return err
}

func (s *Store) AddUserUsage(id int64, up, down int64) {
	_, _ = s.db.Exec(`UPDATE users SET used_up = used_up + ?, used_down = used_down + ?, last_seen = ? WHERE id = ?`,
		up, down, now(), id)
}

func (s *Store) ResetUserUsage(id int64) error {
	if _, err := s.db.Exec(`UPDATE users SET used_up = 0, used_down = 0 WHERE id = ?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM user_counters WHERE user_id = ?`, id)
	return err
}

func (s *Store) ResetAllCounters() error {
	_, err := s.db.Exec(`DELETE FROM user_counters`)
	return err
}

// ActiveUsers 返回应当下发给 xray 的用户：启用、未到期、未超额。
func (s *Store) ActiveUsers() ([]*User, error) {
	rows, err := s.db.Query(`SELECT ` + userCols + ` FROM users WHERE enabled = 1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ts := now()
	out := []*User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		if u.ExpiresAt > 0 && u.ExpiresAt <= ts {
			continue
		}
		if u.QuotaBytes > 0 && u.UsedUp+u.UsedDown >= u.QuotaBytes {
			continue
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ---------- counters & daily usage ----------

func (s *Store) GetUserCounter(nodeID, userID int64) (up, down int64, ok bool) {
	err := s.db.QueryRow(`SELECT up, down FROM user_counters WHERE node_id = ? AND user_id = ?`,
		nodeID, userID).Scan(&up, &down)
	return up, down, err == nil
}

func (s *Store) SetUserCounter(nodeID, userID, up, down int64) {
	_, _ = s.db.Exec(`INSERT INTO user_counters(node_id, user_id, up, down) VALUES(?,?,?,?)
		ON CONFLICT(node_id, user_id) DO UPDATE SET up = excluded.up, down = excluded.down`,
		nodeID, userID, up, down)
}

func (s *Store) AddDailyUsage(nodeID, userID, up, down int64) {
	if up == 0 && down == 0 {
		return
	}
	day := time.Now().UTC().Format("2006-01-02")
	_, _ = s.db.Exec(`INSERT INTO usage_daily(day, node_id, user_id, up, down) VALUES(?,?,?,?,?)
		ON CONFLICT(day, node_id, user_id) DO UPDATE SET up = up + excluded.up, down = down + excluded.down`,
		day, nodeID, userID, up, down)
}

// TrafficSeries 返回最近 days 天每天的总流量（上行+下行，字节）。
func (s *Store) TrafficSeries(days int) ([]int64, []int64, error) {
	ups := make([]int64, days)
	downs := make([]int64, days)
	rows, err := s.db.Query(`SELECT day, SUM(up), SUM(down) FROM usage_daily
		WHERE day >= date('now', ?) AND user_id > 0 GROUP BY day`, fmt.Sprintf("-%d day", days))
	if err != nil {
		return ups, downs, err
	}
	defer rows.Close()
	idx := map[string]int{}
	for i := 0; i < days; i++ {
		d := time.Now().UTC().AddDate(0, 0, -(days - 1 - i)).Format("2006-01-02")
		idx[d] = i
	}
	for rows.Next() {
		var day string
		var u, d int64
		if rows.Scan(&day, &u, &d) != nil {
			continue
		}
		if i, ok := idx[day]; ok {
			ups[i], downs[i] = u, d
		}
	}
	return ups, downs, rows.Err()
}

func (s *Store) TopUsers(limit int) ([]*User, error) {
	rows, err := s.db.Query(`SELECT `+userCols+` FROM users
		ORDER BY (used_up + used_down) DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CountUsers 返回总用户数与启用用户数。
func (s *Store) CountUsers() (total, enabled int, err error) {
	err = s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(enabled), 0) FROM users`).Scan(&total, &enabled)
	return
}

func (s *Store) TotalUsage() (up, down int64) {
	_ = s.db.QueryRow(`SELECT COALESCE(SUM(used_up),0), COALESCE(SUM(used_down),0) FROM users`).Scan(&up, &down)
	return
}

func (s *Store) TodayUsage() (up, down int64) {
	day := time.Now().UTC().Format("2006-01-02")
	_ = s.db.QueryRow(`SELECT COALESCE(SUM(up),0), COALESCE(SUM(down),0) FROM usage_daily WHERE day = ? AND user_id > 0`, day).
		Scan(&up, &down)
	return
}

// ---------- helpers ----------

func uuidV4() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// FormatBytes 供 UI/日志复用的可读字节数。
func FormatBytes(v int64) string {
	const unit = 1024
	if v < unit {
		return strconv.FormatInt(v, 10) + " B"
	}
	div, exp := int64(unit), 0
	for n := v / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(v)/float64(div), "KMGTPE"[exp])
}

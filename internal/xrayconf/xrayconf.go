// Package xrayconf 把面板里的节点/用户编译成一份完整的 Xray-core config.json。
//
// 这是「控制面只描述意图，agent 只执行」的关键：面板永远下发整份配置，
// agent 不做任何合并，重启后状态即与控制面一致。
package xrayconf

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"xpanel/internal/store"
)

// StatsAddr 是 xray 本地 stats/api 监听地址，agent 通过它读取每用户流量。
const (
	StatsPort    = 10085
	StatsAddr    = "127.0.0.1:10085"
	APITag       = "api"
	InboundTag   = "inbound"
	DataDir      = "/var/lib/xpanel"
	CertFile     = DataDir + "/cert.pem"
	KeyFile      = DataDir + "/key.pem"
	ConfigFile   = DataDir + "/config.json"
	DefaultDNSSN = "www.microsoft.com"
	DefaultDest  = "www.microsoft.com:443"
)

// Files 是 agent 需要写到磁盘的辅助文件（目前只有 WS+TLS 的证书）。
type Files map[string]string

// Result 是下发给 agent 的完整意图。
type Result struct {
	Config json.RawMessage
	Files  Files
}

type client struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Flow  string `json:"flow,omitempty"`
}

type tlsCert struct {
	CertificateFile string `json:"certificateFile"`
	KeyFile         string `json:"keyFile"`
}

type tlsSettings struct {
	Certificates []tlsCert `json:"certificates"`
	ALPN         []string  `json:"alpn,omitempty"`
}

type realitySettings struct {
	Show        bool     `json:"show"`
	Xver        int      `json:"xver"`
	Dest        string   `json:"dest"`
	ServerNames []string `json:"serverNames"`
	PrivateKey  string   `json:"privateKey"`
	ShortIDs    []string `json:"shortIds"`
}

type wsSettings struct {
	Path string `json:"path"`
}

type streamSettings struct {
	Network         string           `json:"network"`
	Security        string           `json:"security"`
	RealitySettings *realitySettings `json:"realitySettings,omitempty"`
	TLSSettings     *tlsSettings     `json:"tlsSettings,omitempty"`
	WSSettings      *wsSettings      `json:"wsSettings,omitempty"`
}

type vlessSettings struct {
	Clients    []client `json:"clients"`
	Decryption string   `json:"decryption"`
}

type inbound struct {
	Tag            string          `json:"tag"`
	Listen         string          `json:"listen,omitempty"`
	Port           int             `json:"port,omitempty"`
	Protocol       string          `json:"protocol"`
	Settings       json.RawMessage `json:"settings,omitempty"`
	StreamSettings *streamSettings `json:"streamSettings,omitempty"`
	Sniffing       json.RawMessage `json:"sniffing,omitempty"`
}

func Build(n *store.Node, users []*store.User) (*Result, error) {
	if n.Port <= 0 || n.Port > 65535 {
		return nil, errors.New("节点端口无效")
	}
	clients := make([]client, 0, len(users))
	for _, u := range users {
		c := client{ID: u.UUID, Email: u.UUID}
		if n.Security == "reality" || n.Transport == "tcp" {
			c.Flow = n.Flow
		}
		clients = append(clients, c)
	}

	settings, _ := json.Marshal(vlessSettings{Clients: clients, Decryption: "none"})

	st := &streamSettings{Network: n.Transport, Security: n.Security}
	files := Files{}
	switch n.Transport {
	case "ws":
		path := n.Path
		if path == "" {
			path = "/"
		}
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		st.WSSettings = &wsSettings{Path: path}
	case "tcp":
	default:
		return nil, fmt.Errorf("不支持的传输方式: %s", n.Transport)
	}

	switch n.Security {
	case "reality":
		if n.PrivateKey == "" || len(n.ShortID) == 0 {
			return nil, errors.New("Reality 节点缺少私钥或 shortId")
		}
		if n.Transport != "tcp" {
			return nil, errors.New("Reality 仅支持 TCP 传输")
		}
		sni := n.SNI
		if sni == "" {
			sni = DefaultDNSSN
		}
		dest := n.Dest
		if dest == "" {
			dest = sni + ":443"
		}
		st.RealitySettings = &realitySettings{
			Show:        false,
			Xver:        0,
			Dest:        dest,
			ServerNames: []string{sni},
			PrivateKey:  n.PrivateKey,
			ShortIDs:    []string{n.ShortID},
		}
	case "tls":
		if n.CertPEM == "" || n.KeyPEM == "" {
			return nil, errors.New("TLS 节点缺少证书或私钥")
		}
		st.TLSSettings = &tlsSettings{
			Certificates: []tlsCert{{CertificateFile: CertFile, KeyFile: KeyFile}},
			ALPN:         []string{"h2", "http/1.1"},
		}
		files["cert.pem"] = n.CertPEM
		files["key.pem"] = n.KeyPEM
	case "none":
	default:
		return nil, fmt.Errorf("不支持的安全类型: %s", n.Security)
	}

	mainIn := inbound{
		Tag: InboundTag, Listen: "0.0.0.0", Port: n.Port, Protocol: "vless",
		Settings: settings, StreamSettings: st,
		Sniffing: json.RawMessage(`{"enabled":true,"destOverride":["http","tls","quic"]}`),
	}

	apiIn := map[string]any{
		"tag":      APITag,
		"listen":   "127.0.0.1",
		"port":     StatsPort,
		"protocol": "dokodemo-door",
		"settings": map[string]any{"address": "127.0.0.1"},
	}

	cfg := map[string]any{
		"log": map[string]any{"loglevel": "warning", "access": "none"},
		"stats":                                 map[string]any{},
		"api":                                   map[string]any{"tag": APITag, "services": []string{"StatsService"}},
		"policy": map[string]any{
			"levels": map[string]any{
				"0": map[string]any{"statsUserUplink": true, "statsUserDownlink": true},
			},
			"system": map[string]any{
				"statsInboundUplink":    true,
				"statsInboundDownlink":  true,
				"statsOutboundUplink":   true,
				"statsOutboundDownlink": true,
			},
		},
		"inbounds": []any{mainIn, apiIn},
		"outbounds": []any{
			map[string]any{"protocol": "freedom", "tag": "direct", "settings": map[string]any{}},
			map[string]any{"protocol": "blackhole", "tag": "blocked"},
		},
		"routing": map[string]any{
			"domainStrategy": "AsIs",
			"rules": []any{
				map[string]any{"type": "field", "inboundTag": []string{APITag}, "outboundTag": APITag},
				map[string]any{"type": "field", "protocol": []string{"bittorrent"}, "outboundTag": "blocked"},
			},
		},
	}

	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return &Result{Config: raw, Files: files}, nil
}

// ShareLink 生成一条 vless:// 分享链接。
func ShareLink(n *store.Node, u *store.User) string {
	if n.Address == "" {
		return ""
	}
	q := []string{"encryption=none", "type=" + n.Transport, "security=" + n.Security}
	switch n.Security {
	case "reality":
		sni := n.SNI
		if sni == "" {
			sni = DefaultDNSSN
		}
		q = append(q, "sni="+sni, "fp=chrome", "pbk="+n.PublicKey, "sid="+n.ShortID)
		if n.Flow != "" {
			q = append(q, "flow="+n.Flow)
		}
	case "tls":
		sni := n.SNI
		if sni != "" {
			q = append(q, "sni="+sni, "fp=chrome", "alpn=h2%2Chttp%2F1.1")
		}
	}
	if n.Transport == "ws" {
		q = append(q, "path="+esc(n.Path), "host="+esc(n.SNI))
	}
	frag := n.Name
	if u != nil && u.Name != "" {
		frag = n.Name + "-" + u.Name
	}
	return fmt.Sprintf("vless://%s@%s:%d?%s#%s", u.UUID, hostForLink(n.Address), n.Port,
		strings.Join(q, "&"), esc(frag))
}

func hostForLink(addr string) string {
	if strings.Contains(addr, ":") && !strings.HasPrefix(addr, "[") {
		return "[" + addr + "]"
	}
	return addr
}

func esc(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// GenerateRealityKeys 生成 x25519 密钥对（base64url，与 xray x25519 一致）。
func GenerateRealityKeys() (priv, pub string, err error) {
	curve := ecdh.X25519()
	key, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.RawURLEncoding.EncodeToString(key.Bytes()),
		base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), nil
}

// RandomShortID 生成 8 位十六进制 shortId。
func RandomShortID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// RandomPath 生成随机的 WS 路径。
func RandomPath() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "/" + base64.RawURLEncoding.EncodeToString(b)
}

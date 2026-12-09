// xpanel 控制面：单二进制，内嵌 Web UI，SQLite 存储。
package main

import (
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"xpanel/internal/panel"
	"xpanel/internal/store"
	"xpanel/internal/web"
)

var version = "0.1.0"

func main() {
	var (
		dataDir   = flag.String("data-dir", "/var/lib/xpanel", "数据目录")
		listen    = flag.String("listen", ":8080", "监听地址")
		adminUser = flag.String("admin-user", "", "初始管理员用户名（仅首次初始化生效）")
		adminPass = flag.String("admin-pass", "", "初始管理员密码（仅首次初始化生效）")
		certFile  = flag.String("tls-cert", "", "TLS 证书路径（可选）")
		keyFile   = flag.String("tls-key", "", "TLS 私钥路径（可选）")
		showVer   = flag.Bool("version", false, "打印版本")
	)
	flag.Parse()
	if *showVer {
		fmt.Println(version)
		return
	}

	if err := os.MkdirAll(*dataDir, 0o750); err != nil {
		log.Fatalf("创建数据目录失败: %v", err)
	}
	applyPendingRestore(*dataDir)
	st, err := store.Open(filepath.Join(*dataDir, "xpanel.db"))
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer st.Close()

	if err := ensureAdmin(st, *dataDir, *adminUser, *adminPass); err != nil {
		log.Fatalf("初始化管理员失败: %v", err)
	}
	if st.GetSetting("panel_name", "") == "" {
		_ = st.SetSetting("panel_name", "xpanel")
	}
	if st.GetSetting("sync_interval", "") == "" {
		_ = st.SetSetting("sync_interval", "10")
	}

	srv := panel.New(st, version, *dataDir)

	go func() {
		for range time.Tick(20 * time.Second) {
			if err := srv.MarkOffline(); err != nil {
				log.Printf("标记离线节点失败: %v", err)
			}
		}
	}()

	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv.Handler(web.Handler()),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
		<-ch
		log.Println("正在退出…")
		_ = httpSrv.Close()
	}()

	log.Printf("xpanel %s 已启动，监听 %s，数据目录 %s", version, *listen, *dataDir)
	if *certFile != "" && *keyFile != "" {
		err = httpSrv.ListenAndServeTLS(*certFile, *keyFile)
	} else {
		err = httpSrv.ListenAndServe()
	}
	if err != nil && err != http.ErrServerClosed {
		log.Fatalf("服务退出: %v", err)
	}
}

// applyPendingRestore 在启动时应用上传的备份文件（上传后进程会退出等待重启）。
func applyPendingRestore(dataDir string) {
	pending := filepath.Join(dataDir, ".restore.db")
	fi, err := os.Stat(pending)
	if err != nil || fi.Size() < 512 {
		return
	}
	head := make([]byte, 16)
	f, err := os.Open(pending)
	if err != nil {
		return
	}
	_, _ = f.Read(head)
	f.Close()
	if string(head) != "SQLite format 3\x00" {
		log.Printf("忽略无效的恢复文件 %s", pending)
		_ = os.Remove(pending)
		return
	}
	db := filepath.Join(dataDir, "xpanel.db")
	_ = os.Remove(db + "-wal")
	_ = os.Remove(db + "-shm")
	_ = os.Remove(db)
	if err := os.Rename(pending, db); err != nil {
		log.Printf("应用恢复文件失败: %v", err)
		return
	}
	log.Printf("已应用上传的数据库备份")
}

func ensureAdmin(st *store.Store, dataDir, user, pass string) error {
	if st.AdminExists() {
		return nil
	}
	if user == "" {
		user = os.Getenv("XPANEL_ADMIN_USER")
	}
	if user == "" {
		user = "admin"
	}
	if pass == "" {
		pass = os.Getenv("XPANEL_ADMIN_PASS")
	}
	generated := false
	if pass == "" {
		b := make([]byte, 15)
		_, _ = rand.Read(b)
		pass = base64.RawURLEncoding.EncodeToString(b)
		generated = true
	}
	if err := st.CreateAdmin(user, pass); err != nil {
		return err
	}
	if generated {
		line := fmt.Sprintf("username: %s\npassword: %s\n", user, pass)
		p := filepath.Join(dataDir, "initial-admin.txt")
		if err := os.WriteFile(p, []byte(line), 0o600); err != nil {
			return err
		}
		log.Printf("已创建初始管理员 %s，密码写入 %s（请登录后立即修改）", user, p)
	} else {
		log.Printf("已创建初始管理员 %s", user)
	}
	return nil
}

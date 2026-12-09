// xpanel-agent：节点侧单二进制，负责拉配置、管 Xray 进程、上报流量。
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"xpanel/internal/agent"
)

var version = "0.1.0"

func main() {
	var (
		panel    = flag.String("panel", "", "控制面地址，例如 https://panel.example.com")
		token    = flag.String("token", "", "节点密钥")
		dataDir  = flag.String("data-dir", "/var/lib/xpanel", "数据目录")
		xrayBin  = flag.String("xray", "/usr/local/bin/xray", "xray 可执行文件路径")
		interval = flag.Duration("interval", 10*time.Second, "同步间隔")
		insecure = flag.Bool("insecure", false, "跳过面板证书校验（自签证书时使用）")
		showVer  = flag.Bool("version", false, "打印版本")
	)
	flag.Parse()
	if *showVer {
		fmt.Println(version)
		return
	}
	if *panel == "" || *token == "" {
		fmt.Fprintln(os.Stderr, "必须提供 -panel 与 -token")
		os.Exit(2)
	}

	log.SetFlags(log.LstdFlags)
	a := agent.New(agent.Config{
		PanelURL: *panel,
		Token:    *token,
		DataDir:  *dataDir,
		XrayBin:  *xrayBin,
		Interval: *interval,
		Insecure: *insecure,
		Version:  version,
	})

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	log.Printf("xpanel-agent %s 启动，面板 %s", version, *panel)
	if err := a.Run(ctx); err != nil {
		log.Fatalf("agent 退出: %v", err)
	}
}

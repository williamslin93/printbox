// PrintBox — 面向 ARM 边缘设备的轻量打印服务。
// 基于 Gin 提供打印路由，打印后端抽象为可替换引擎。
package main

import (
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"printbox/internal/config"
	"printbox/internal/printer"
	"printbox/internal/router"
	"printbox/internal/service"
	"printbox/internal/store"
)

func main() {
	cfgPath := flag.String("config", "", "配置文件路径（默认使用内置默认值）")
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("加载配置失败: %v", err)
	}

	st, err := store.Open(cfg.Store.Path)
	if err != nil {
		log.Fatalf("初始化存储失败: %v", err)
	}
	defer st.Close()

	engine, err := printer.New(cfg.Printer)
	if err != nil {
		log.Fatalf("初始化打印引擎失败: %v", err)
	}
	log.Printf("打印引擎: %s", engine.Name())

	svc := service.New(cfg, st, engine)

	r := router.New(cfg, svc)
	addr := cfg.Server.Host + ":" + itoa(cfg.Server.Port)

	go func() {
		log.Printf("PrintBox v%s 启动: http://%s  (设备ID: %s)", config.Version, addr, cfg.Device.ID)
		if err := r.Run(addr); err != nil {
			log.Fatalf("HTTP 服务异常: %v", err)
		}
	}()

	// 优雅退出
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("收到退出信号，关闭服务...")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	buf := make([]byte, 0, 8)
	for n > 0 {
		buf = append([]byte{byte('0' + n%10)}, buf...)
		n /= 10
	}
	return string(buf)
}

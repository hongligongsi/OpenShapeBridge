// OpenShapeBridge —— 本地三维模型转换 / 查看服务（纯 Go 单二进制 + CGO OpenCascade）。
// 以 --worker 参数启动进入单任务转换子进程；--preview 进入单任务预览子进程；默认启动本机 HTTP 服务。
package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"openshapebridge/internal/config"
	"openshapebridge/internal/engine"
	"openshapebridge/internal/server"
)

func main() {
	// 子进程工作模式：这种方式让主服务与 worker 共用同一个二进制，
	// 无需任何外部运行时（Node / Python），同时保持每任务进程隔离与超时强杀。
	for _, arg := range os.Args[1:] {
		if arg == "--worker" {
			os.Exit(engine.RunWorkerCLI())
		}
		if arg == "--preview" {
			os.Exit(engine.RunPreviewCLI())
		}
	}

	app, err := server.NewApp(config.DataDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "启动失败：%v\n", err)
		os.Exit(1)
	}

	port := config.Port()
	var listener net.Listener
	for attempt := 0; attempt < 12; attempt++ {
		addr := fmt.Sprintf("%s:%d", config.Host, port)
		listener, err = net.Listen("tcp", addr)
		if err == nil {
			break
		}
		port++
	}
	if listener == nil {
		fmt.Fprintf(os.Stderr, "无法在 %s 上监听端口：%v\n", config.Host, err)
		os.Exit(1)
	}

	srv := &http.Server{
		Handler:           app.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		// 不做全局 WriteTimeout，避免大文件下载被提前截断。
	}
	bridge := engine.ResolveBridge()
	fmt.Printf("\n  OpenShapeBridge %s 已就绪\n", config.AppVersion)
	fmt.Printf("  地址:        http://%s:%d\n", config.Host, port)
	fmt.Printf("  数据目录:    %s\n", config.DataDir())
	fmt.Printf("  保留策略:    %.0f 小时（成功即删除输入副本）\n", config.RetentionHours)
	fmt.Printf("  原生桥接:    %s\n", bridge.Label)
	fmt.Printf("  隐私策略:    仅本机回环 · 零上传 · 零遥测\n\n")

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		app.Manager.Shutdown()
	}()

	if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "服务异常：%v\n", err)
		os.Exit(1)
	}
	app.Manager.Shutdown()
}

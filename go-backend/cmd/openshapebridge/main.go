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

	// 安全策略：监听非回环地址（0.0.0.0 等，即服务器 / 容器部署）时，默认必须设置
	// CX_AUTH_TOKEN 访问令牌，否则拒绝启动——公网裸奔是不可接受的默认值。
	// 豁免路径：显式设置 CX_ALLOW_NO_TOKEN=1（无登录公开部署，任何人可上传），此时放行但给出醒目风险提示。
	if !config.IsLoopbackBind() && config.AuthToken == "" {
		if !config.AllowNoToken {
			fmt.Fprintln(os.Stderr, "安全策略：监听非回环地址（如 0.0.0.0）时必须设置 CX_AUTH_TOKEN 访问令牌。")
			fmt.Fprintln(os.Stderr, "示例：CX_AUTH_TOKEN=$(openssl rand -hex 32) CX_HOST=0.0.0.0 ./OpenShapeBridge")
			fmt.Fprintln(os.Stderr, "如确要无登录公开部署（任何人可上传文件、占用转换资源），显式加 CX_ALLOW_NO_TOKEN=1。")
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "警告：CX_ALLOW_NO_TOKEN=1，服务将以「无需登录、任何人可上传」的方式对外开放。")
		fmt.Fprintln(os.Stderr, "任何人都能上传文件并占用 CPU / 内存转换资源；请确认网络环境可信或这就是你的意图。")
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
	// 隐私文案随部署模式切换：本地模式是「零上传」承诺；服务器模式（鉴权或无登录公开部署）
	// 如实说明文件上传到这台服务器处理。无登录公开部署在令牌行如实标注「未启用」。
	privacy := "仅本机回环 · 零上传 · 零遥测"
	if config.DeployMode() == "server" {
		privacy = "服务器部署 · 文件仅在本服务器处理 · 按保留期自动清理 · 零遥测"
	}
	fmt.Printf("\n  OpenShapeBridge %s 已就绪\n", config.AppVersion)
	fmt.Printf("  地址:        http://%s:%d\n", config.Host, port)
	fmt.Printf("  数据目录:    %s\n", config.DataDir())
	fmt.Printf("  保留策略:    %.0f 小时（成功即删除输入副本）\n", config.RetentionHours)
	fmt.Printf("  原生桥接:    %s\n", bridge.Label)
	switch {
	case config.AuthToken != "":
		fmt.Printf("  访问令牌:    已启用（CX_AUTH_TOKEN）\n")
	case config.DeployMode() == "server":
		// 无登录公开部署：与上面的启动警告呼应，横幅里再留一次痕。
		fmt.Printf("  访问令牌:    未启用（CX_ALLOW_NO_TOKEN=1，任何人可上传）\n")
	}
	fmt.Printf("  隐私策略:    %s\n\n", privacy)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		app.Manager.Shutdown()
		app.Split.Shutdown()
		app.PrintRisk.Shutdown()
		app.CNC.Shutdown()
	}()

	if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "服务异常：%v\n", err)
		os.Exit(1)
	}
	app.Manager.Shutdown()
	app.Split.Shutdown()
	app.PrintRisk.Shutdown()
	app.CNC.Shutdown()
}

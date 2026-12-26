package server

import (
	"embed"
	"io/fs"
	"os"
)

// webassets.go 决定前端页面从哪里来。
//
// 前端构建产物内嵌进二进制，分发时只需 OpenShapeBridge.exe 与 OpenCascade 运行库。
// all: 前缀让 embed 包含以点或下划线开头的文件（默认会跳过），与 dist/ 的内容一一对应。
// 编译时 go-backend/internal/server/webdist/ 目录必须存在且含 index.html——这就是它被 git 追踪的原因。
//
//go:embed all:webdist
var embeddedWeb embed.FS

// buildWebFS 选择前端资源来源：
//   - 开发模式：磁盘上存在 dist/ 时优先使用，便于改完前端直接刷新；
//   - 发布模式：使用编译期嵌入的 webdist，无需外置目录。
//
// distDir 由 findDistDir 探测（exe 同级 / 工作目录 / 上级目录的 dist/），为空表示没找到。
// 返回的 fs.FS 根目录直接对应 dist/ 或 webdist/ 的内容（index.html 在根），
// handleStatic 用相对路径从中读文件。返回 nil 只在 fs.Sub 失败时发生（实际上不会，路径是常量）。
func buildWebFS(distDir string) fs.FS {
	if distDir != "" {
		return os.DirFS(distDir)
	}
	sub, err := fs.Sub(embeddedWeb, "webdist")
	if err != nil {
		return nil
	}
	return sub
}

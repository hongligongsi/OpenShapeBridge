package server

import (
	"embed"
	"io/fs"
	"os"
)

// 前端构建产物内嵌进二进制，分发时只需 OpenShapeBridge.exe 与 OpenCascade 运行库。
//
//go:embed all:webdist
var embeddedWeb embed.FS

// buildWebFS 选择前端资源来源：
//   - 开发模式：磁盘上存在 dist/ 时优先使用，便于改完前端直接刷新；
//   - 发布模式：使用编译期嵌入的 webdist，无需外置目录。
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

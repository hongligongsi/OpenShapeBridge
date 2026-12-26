// Package config 集中管理运行时上限与本地路径，与 Node 版 server/config.mjs 保持完全一致。
package config

import (
	"os"
	"path/filepath"
	"strconv"
)

const (
	AppName    = "OpenShapeBridge"
	AppVersion = "1.0.0"

	// 需求硬约束：任意输入文件不超过 100 MB（STL 尤其严格）。
	MaxFileMB    = 100
	MaxFileBytes = MaxFileMB * 1024 * 1024

	// 超过该体积即提示「文件较大，转换耗时更长」。
	LargeFileMB    = 20
	LargeFileBytes = LargeFileMB * 1024 * 1024

	// 单次最多同时添加 24 个文件，避免浏览器与队列过载。
	MaxBatchFiles = 24
	// 压缩包内文件数量上限（需求文档 §11 / §17.3）。
	MaxArchiveFiles = 50
	// 压缩包解压后总字节上限，防止压缩炸弹。
	MaxArchiveTotalBytes = 300 * 1024 * 1024
	MaxHistory           = 200

	// 仅监听回环地址：不做局域网共享，也不暴露到公网。
	Host        = "127.0.0.1"
	DefaultPort = 5178
)

// 可从环境变量覆盖的运行时参数。
var (
	// STL 三角面上限：默认 2,000,000 面，与「单文件 ≤ 100 MB」的体积上限对齐
	// （100 MB 二进制 STL 约 2,097,152 面）。精简写出后每面约 0.72 KB STEP。
	MaxSTLTriangles  = envPositiveInt("CX_MAX_STL_TRIANGLES", 2000000)
	RetentionHours   = envPositiveFloat("CX_RETENTION_HOURS", 24)
	ConvertTimeoutMs = envPositiveInt("CX_CONVERT_TIMEOUT_MS", 180000)
	BridgeTimeoutMs  = envPositiveInt("CX_BRIDGE_TIMEOUT_MS", 300000)
)

func envPositiveInt(key string, fallback int) int {
	v, err := strconv.Atoi(os.Getenv(key))
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

func envPositiveFloat(key string, fallback float64) float64 {
	v, err := strconv.ParseFloat(os.Getenv(key), 64)
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

// DataDir 返回本地数据目录：默认位于可执行文件同级 .openshapebridge/，可用 CX_DATA_DIR 覆盖。
func DataDir() string {
	if dir := os.Getenv("CX_DATA_DIR"); dir != "" {
		return dir
	}
	exe, err := os.Executable()
	if err == nil {
		return filepath.Join(filepath.Dir(exe), ".openshapebridge")
	}
	wd, _ := os.Getwd()
	return filepath.Join(wd, ".openshapebridge")
}

func Port() int {
	return envPositiveInt("PORT", DefaultPort)
}

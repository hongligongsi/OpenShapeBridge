//go:build windows

package main

import (
	"io"
	"os"
	"syscall"
	"unsafe"
)

// kernel32!WriteConsoleW：以 UTF-16 直接写控制台，不经过代码页转换。
var procWriteConsoleW = syscall.NewLazyDLL("kernel32.dll").NewProc("WriteConsoleW")

// consoleWriter 把启动横幅等文本按 Unicode 直接写入 Windows 控制台。
//
// 为什么不用 os.Stdout 原样输出：Go 向控制台写的是 UTF-8 字节，最终由控制台按当前代码页解码；
// 在部分终端（旧版 conhost + chcp 65001）中文会被重复或乱码。PowerShell 的 Write-Host 走
// WriteConsoleW，所以同一窗口里 PowerShell 的中文正常、Go 输出的中文不正常——这里改成与
// PowerShell 同一条路径，与代码页无关。
//
// 输出被重定向到文件 / 管道时（GetConsoleMode 失败）直接返回原 *os.File，保持纯 UTF-8 字节，
// 不影响日志采集与测试断言。
type consoleWriter struct {
	fallback io.Writer
	handle   syscall.Handle
	console  bool
}

func newConsoleOut(f *os.File) io.Writer {
	var mode uint32
	handle := syscall.Handle(f.Fd())
	if err := syscall.GetConsoleMode(handle, &mode); err != nil {
		return f
	}
	return &consoleWriter{fallback: f, handle: handle, console: true}
}

func (w *consoleWriter) Write(p []byte) (int, error) {
	if !w.console {
		return w.fallback.Write(p)
	}
	units := encodeConsoleText(p)
	for len(units) > 0 {
		var written uint32
		ok, _, callErr := procWriteConsoleW.Call(
			uintptr(w.handle),
			uintptr(unsafe.Pointer(&units[0])),
			uintptr(len(units)),
			uintptr(unsafe.Pointer(&written)),
			0,
		)
		if ok == 0 {
			return 0, callErr
		}
		if written == 0 {
			// 理论上不会发生：避免死循环，按写入失败处理。
			return 0, io.ErrShortWrite
		}
		units = units[written:]
	}
	return len(p), nil
}

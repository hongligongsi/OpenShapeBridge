//go:build !windows

package main

import (
	"io"
	"os"
)

// newConsoleOut 在 Linux / macOS 上终端本身就是 UTF-8，不需要额外转换，直接用原句柄。
func newConsoleOut(f *os.File) io.Writer { return f }

package main

import "unicode/utf16"

// encodeConsoleText 把 UTF-8 文本转成 Windows 控制台宽字符序列：
//   - 裸 \n 规范成 \r\n：WriteConsoleW 不做换行翻译，只写 \n 时光标不会回到行首；
//   - 其余字符（含中文、符号）按 UTF-16 编码，由控制台按字体渲染，与代码页无关。
//
// 单独放在无构建标签的文件里，便于在任意平台（含 Linux 交叉跑单测）验证换行与编码规则。
func encodeConsoleText(p []byte) []uint16 {
	runes := []rune(string(p))
	out := make([]uint16, 0, len(runes)+8)
	for i, r := range runes {
		if r == '\n' && (i == 0 || runes[i-1] != '\r') {
			out = append(out, '\r', '\n')
			continue
		}
		out = utf16.AppendRune(out, r)
	}
	return out
}

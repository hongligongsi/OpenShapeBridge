//go:build windows

package main

import "testing"

// TestEncodeConsoleText 验证控制台文本转换：\n 补成 \r\n、已有的 \r\n 不重复补、中文按 UTF-16 编码。
func TestEncodeConsoleText(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []uint16
	}{
		{"裸换行补 \\r", "a\nb", []uint16{'a', '\r', '\n', 'b'}},
		{"已有 \\r\\n 不重复", "a\r\nb", []uint16{'a', '\r', '\n', 'b'}},
		{"开头换行", "\nab", []uint16{'\r', '\n', 'a', 'b'}},
		{"中文按 UTF-16 码元", "就绪", []uint16{0x5C31, 0x7EEA}},
		{"符号与空格原样", " · ", []uint16{' ', 0x00B7, ' '}},
	}
	for _, tc := range cases {
		got := encodeConsoleText([]byte(tc.in))
		if len(got) != len(tc.want) {
			t.Fatalf("%s：长度不符 got=%v want=%v", tc.name, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%s：第 %d 个码元不符 got=%v want=%v", tc.name, i, got, tc.want)
			}
		}
	}
}

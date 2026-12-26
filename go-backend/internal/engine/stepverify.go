package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"regexp"
	"strings"
)

// StepVerifyResult 是 STEP 结构完整性校验结果。
//   - OK：恒为 true（校验不通过时直接返回 error，不会返回 OK=false 的结果）。
//   - Bytes / Faces：文件字节数与 ADVANCED_FACE 实体数。
//   - Closed / Representation：含 MANIFOLD_SOLID_BREP + CLOSED_SHELL 即视为封闭实体（"solid"），
//     否则含 SHELL_BASED_SURFACE_MODEL 或 OPEN_SHELL 即为曲面壳体（"surface"）。
//   - SurfaceModels / OpenShells：对应实体的出现次数，供诊断用（正常应为 0 或 1）。
type StepVerifyResult struct {
	OK             bool   `json:"ok"`
	Bytes          int64  `json:"bytes"`
	Faces          int    `json:"faces"`
	Closed         bool   `json:"closed"`
	Representation string `json:"representation"`
	SurfaceModels  int    `json:"surfaceModels"`
	OpenShells     int    `json:"openShells"`
}

// 需要在 STEP 文本中统计的五种实体关键字。只匹配「关键字 + 左括号」，
// 不会被产品名等字符串字面量里的同名词误触发（字符串里出现 "ADVANCED_FACE(" 的概率极低且无括号）。
var stepPatterns = map[string]*regexp.Regexp{
	"face":          regexp.MustCompile(`ADVANCED_FACE\s*\(`),
	"manifoldSolid": regexp.MustCompile(`MANIFOLD_SOLID_BREP\s*\(`),
	"closedShell":   regexp.MustCompile(`CLOSED_SHELL\s*\(`),
	"openShell":     regexp.MustCompile(`OPEN_SHELL\s*\(`),
	"surfaceModel":  regexp.MustCompile(`SHELL_BASED_SURFACE_MODEL\s*\(`),
}

// VerifyStepFile 流式校验生成的 STEP 文件：检查 ISO-10303-21 头尾、DATA 段、ADVANCED_FACE 数量与表示类型。
//
// 参数：
//   - filePath：待校验的 STEP 文件路径。
//   - code：校验失败时使用的错误码；空串表示 "E_STEP_VERIFY"。调用方可传 "E_BRIDGE_FAILED" 之类
//     让桥接输出的问题与内置引擎的问题在错误码上区分开。
//
// 这是「不交付半成品」承诺的执行点：写出器跑完不等于文件正确，必须回读确认它至少有合法的头尾、
// 至少一个面、且能判定出实体 / 壳体类型，任何一个条件不满足都返回 error，调用方据此把任务标为失败
// 并删除文件，而不是让用户下载到一个在 CAD 里打不开的东西。
//
// 实现是流式的：每次读 1 MB，用正则统计关键字出现次数，全程不把整个文件读进内存（几百 MB 的 STEP 很常见）。
// 跨块的关键字靠「保留上一块末尾 96 字节 + 本块拼接后再匹配」处理：96 字节远长于最长的关键字，
// 所以被块边界截断的关键字一定能在拼接后的窗口里完整出现；再用 loc[1] > len(tail) 排除 overlap 区的重复计数。
//
// 可能的错误：文件不是普通文件或小于 200 字节（连一个最简 STEP 的框架都放不下）、
// 打开 / 读取失败（原始 os 错误）、校验不通过（code 对应的 ConversionError，500）。
func VerifyStepFile(filePath, code string) (*StepVerifyResult, error) {
	if code == "" {
		code = "E_STEP_VERIFY"
	}
	stat, err := os.Stat(filePath)
	if err != nil {
		return nil, err
	}
	if !stat.Mode().IsRegular() || stat.Size() < 200 {
		return nil, newError(code, "生成的 STEP 文件为空或不完整。", 500, "")
	}
	file, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	const overlap = 96
	chunk := make([]byte, 1024*1024)
	counts := map[string]int{"face": 0, "manifoldSolid": 0, "closedShell": 0, "openShell": 0, "surfaceModel": 0}
	var head, tail string
	for {
		n, err := file.Read(chunk)
		if n > 0 {
			text := string(chunk[:n])
			if head == "" {
				head = text
				if len(head) > 4096 {
					head = head[:4096]
				}
			}
			window := tail + text
			for name, re := range stepPatterns {
				for _, loc := range re.FindAllStringIndex(window, -1) {
					// 只统计「在本次新读入的文本里才结束」的匹配，避免 overlap 区域被重复计数；
					// 若关键字恰好在块边界被截断，它的结尾落在新文本中，仍会被正确计入。
					if loc[1] > len(tail) {
						counts[name]++
					}
				}
			}
			if len(window) > overlap {
				tail = window[len(window)-overlap:]
			} else {
				tail = window
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}

	hasHeader := strings.Contains(head, "ISO-10303-21;") &&
		strings.Contains(head, "HEADER;") && strings.Contains(head, "DATA;")
	hasTrailer := strings.Contains(tail, "END-ISO-10303-21;")
	closed := counts["manifoldSolid"] > 0 && counts["closedShell"] > 0
	surface := counts["surfaceModel"] > 0 || counts["openShell"] > 0
	if !hasHeader || !hasTrailer || counts["face"] == 0 || (!closed && !surface) {
		return nil, newError(code, "生成的 STEP 文件未通过完整性校验，已阻止交付半成品。", 500,
			"请重试；若仍失败，请尝试在建模软件中修复或简化模型。")
	}
	representation := "surface"
	if closed {
		representation = "solid"
	}
	return &StepVerifyResult{
		OK: true, Bytes: stat.Size(), Faces: counts["face"], Closed: closed,
		Representation: representation,
		SurfaceModels:  counts["surfaceModel"], OpenShells: counts["openShell"],
	}, nil
}

// SHA256File 流式计算文件 SHA-256，返回十六进制字符串。
// 用于 OCCT 与桥接路径的输出（它们不是经 stepLineWriter 写出的，没有顺手算指纹）；
// 自研写出器的输出指纹在写出时就有了，不需要再调这个。
// 打开或读取失败时返回原始 os 错误。
func SHA256File(filePath string) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

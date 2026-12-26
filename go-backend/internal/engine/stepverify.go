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
type StepVerifyResult struct {
	OK             bool   `json:"ok"`
	Bytes          int64  `json:"bytes"`
	Faces          int    `json:"faces"`
	Closed         bool   `json:"closed"`
	Representation string `json:"representation"`
	SurfaceModels  int    `json:"surfaceModels"`
	OpenShells     int    `json:"openShells"`
}

var stepPatterns = map[string]*regexp.Regexp{
	"face":          regexp.MustCompile(`ADVANCED_FACE\s*\(`),
	"manifoldSolid": regexp.MustCompile(`MANIFOLD_SOLID_BREP\s*\(`),
	"closedShell":   regexp.MustCompile(`CLOSED_SHELL\s*\(`),
	"openShell":     regexp.MustCompile(`OPEN_SHELL\s*\(`),
	"surfaceModel":  regexp.MustCompile(`SHELL_BASED_SURFACE_MODEL\s*\(`),
}

// VerifyStepFile 流式校验生成的 STEP 文件：检查 ISO-10303-21 头尾、DATA 段、ADVANCED_FACE 数量与表示类型。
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

// SHA256File 流式计算文件 SHA-256。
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

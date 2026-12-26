package engine

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var bridgeVarRe = regexp.MustCompile(`\{(input|output|format|ext|sourceFormat|dir|outputFormat|outputExt)\}`)

const failedBridgeHint = "请确认本机已安装并合法授权 CrossManager Advanced（CLI 仅 Advanced 版提供），或配置自定义 CX_BRIDGE_CMD；文件不会离开本机。"

// TokenizeCommand 轻量命令行分词：支持单/双引号包裹含空格的路径，不经过 shell。
//
// 之所以自己写而不用 shlex 之类的库：需求很简单——按空白切分、尊重引号——而且规则必须与
// docs/bridge-engine.md 里给用户看的示例完全一致，自己实现几十行反而最可控。
// 引号未闭合是配置错误，返回 E_BRIDGE_CONFIG 让用户去检查 CX_BRIDGE_CMD，而不是带着歧义去执行。
func TokenizeCommand(template string) ([]string, error) {
	var tokens []string
	var current strings.Builder
	quote := byte(0)
	hasContent := false
	for i := 0; i < len(template); i++ {
		ch := template[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else {
				current.WriteByte(ch)
			}
		} else if ch == '"' || ch == '\'' {
			quote = ch
			hasContent = true
		} else if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			if hasContent {
				tokens = append(tokens, current.String())
				current.Reset()
				hasContent = false
			}
		} else {
			current.WriteByte(ch)
			hasContent = true
		}
	}
	if quote != 0 {
		return nil, newError("E_BRIDGE_CONFIG", "桥接命令模板中的引号未闭合。", 400, "请检查 CX_BRIDGE_CMD 的引号。")
	}
	if hasContent {
		tokens = append(tokens, current.String())
	}
	return tokens, nil
}

func findOnPath(names []string) string {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		for _, name := range names {
			candidate := filepath.Join(dir, name)
			if stat, err := os.Stat(candidate); err == nil && !stat.IsDir() {
				return candidate
			}
		}
	}
	return ""
}

// ResolveBridge 读取环境变量与 PATH 判断桥接是否已配置；只支持用户自备的合法商业转换器。
func ResolveBridge() BridgeInfo {
	custom := strings.TrimSpace(os.Getenv("CX_BRIDGE_CMD"))
	if custom != "" {
		tokens, err := TokenizeCommand(custom)
		if err != nil {
			return BridgeInfo{Configured: false, Kind: "custom", Label: "自定义桥接命令",
				Detail: err.Error(), Hint: "请检查 CX_BRIDGE_CMD 的引号与占位符。"}
		}
		valid := len(tokens) >= 2
		hasInput, hasOutput := false, false
		for _, t := range tokens {
			if strings.Contains(t, "{input}") {
				hasInput = true
			}
			if strings.Contains(t, "{output}") {
				hasOutput = true
			}
		}
		if !valid || !hasInput || !hasOutput {
			return BridgeInfo{Configured: false, Kind: "custom", Label: "自定义桥接命令",
				Detail: "CX_BRIDGE_CMD 必须包含可执行程序，并同时包含 {input} 与 {output} 占位符。",
				Hint:   `示例：CX_BRIDGE_CMD="C:\Tools\cadconv.exe" --in {input} --out {output} --format {format}`}
		}
		return BridgeInfo{Configured: true, Kind: "custom", Label: "自定义桥接命令",
			Detail: "通过 CX_BRIDGE_CMD 接入的本机命令行转换器。"}
	}

	cmd := strings.TrimSpace(os.Getenv("CX_CROSSMANAGER_CMD"))
	if cmd == "" {
		cmd = findOnPath([]string{"dtk_CrossManagerCmd_x64.exe", "dtk_CrossManagerCmd.exe", "dtk_CrossManagerCmd"})
	}
	if cmd != "" {
		dir := filepath.Dir(cmd)
		config := os.Getenv("CX_CROSSMANAGER_CONFIG")
		if config == "" {
			config = filepath.Join(dir, "dtkConfig.dtk")
		}
		schema := os.Getenv("CX_CROSSMANAGER_SCHEMA")
		if schema == "" {
			schema = filepath.Join(dir, "schema")
		}
		var missing []string
		if _, err := os.Stat(cmd); err != nil {
			missing = append(missing, "CLI 可执行文件")
		}
		if _, err := os.Stat(config); err != nil {
			missing = append(missing, "dtkConfig.dtk")
		}
		if _, err := os.Stat(schema); err != nil {
			missing = append(missing, "schema 目录")
		}
		if len(missing) > 0 {
			return BridgeInfo{Configured: false, Kind: "crossmanager", Label: "DATKIT CrossManager CLI",
				Detail: fmt.Sprintf("已发现 CrossManager 配置，但缺少：%s（%s）。", strings.Join(missing, "、"), dir),
				Hint:   "请把 CX_CROSSMANAGER_CMD、CX_CROSSMANAGER_CONFIG、CX_CROSSMANAGER_SCHEMA 指向 Advanced 版安装目录中的真实文件。"}
		}
		return BridgeInfo{Configured: true, Kind: "crossmanager", Label: "DATKIT CrossManager CLI",
			Detail: fmt.Sprintf("已接入 Advanced CLI：%s。原生 CAD 文件只在本机由 CrossManager 处理。", filepath.Base(cmd))}
	}

	return BridgeInfo{Configured: false, Kind: "", Label: "未接入桥接引擎",
		Detail: "本机未检测到 DATKIT CrossManager Advanced CLI 或自定义桥接命令。",
		Hint:   "SLDPRT / SLDASM / PRT / X_T / JT / SAT / 3DM 需要商用桥接引擎；请查看《桥接引擎接入指南》。"}
}

func summarizeBridgeOutput(text string) string {
	return lastRunes(strings.Join(strings.Fields(text), " "), 260)
}

func lastRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[len(r)-max:])
}

// RunBridgeConversion 调用桥接引擎把输入文件转换为 outFormat 指定的目标格式，并写入 tempOutputPath。
// 中间文件放在短小的纯英文临时目录，规避 CrossManager 对中文/空格路径的已知限制。
//
// 为什么要把输入复制一份而不是直接把 uploads/ 里的路径交给桥接引擎：
//   - 源文件名与数据目录可能含中文、空格或很长的路径，商业转换器对这类路径的兼容性参差不齐；
//   - 固定叫 input.<ext> / output.<ext>，桥接命令模板里的 {input} {output} 占位符就有确定的含义；
//   - 整个工作目录在函数返回时整体删除（defer RemoveAll），桥接引擎产生的任何中间文件都一并清掉。
//
// 安全边界：桥接命令由 TokenizeCommand 分词后直接 exec，不经过 shell，所以命令模板里的引号、
// 分词规则是确定的，也不会被 {input} 里的特殊字符触发命令注入。
//
// 注意：defer 在 worker 子进程被父进程强杀（超时 / 取消）时不会执行，cx_bridge_* 目录可能残留在系统临时目录。
// 它在系统 temp 下、不含源文件名的原始信息（只有 input.<ext>），影响有限；需要时可用 CX_BRIDGE_TMP 指向可定期清理的目录。
func RunBridgeConversion(inputPath, tempOutputPath string, format Format, ext string, outFormat OutputFormat) error {
	bridge := ResolveBridge()
	if !bridge.Configured {
		return newError("E_BRIDGE_REQUIRED",
			fmt.Sprintf("「%s」需要桥接引擎才能转换；当前%s。", outFormat.Label, bridge.Label),
			422, bridge.Hint)
	}
	if outFormat.Ext == "" {
		outFormat, _ = OutputFormatForKey("STP")
	}
	outCode := outFormat.BridgeCode
	if outCode == "" {
		outCode = "STEP"
	}
	baseTmp := os.Getenv("CX_BRIDGE_TMP")
	if baseTmp == "" {
		baseTmp = os.TempDir()
	}
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	workDir := filepath.Join(baseTmp, fmt.Sprintf("cx_bridge_%d_%s", os.Getpid(), hex.EncodeToString(rnd[:])))
	inFile := filepath.Join(workDir, "input."+ext)
	outFile := filepath.Join(workDir, "output."+outFormat.Ext)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return newError("E_BRIDGE_FAILED", "无法创建桥接临时目录。", 500, "请检查系统临时目录权限。")
	}
	defer os.RemoveAll(workDir)

	data, err := os.ReadFile(inputPath)
	if err != nil {
		return newError("E_BRIDGE_FAILED", "读取待转换文件失败。", 500, "")
	}
	if err := os.WriteFile(inFile, data, 0o644); err != nil {
		return newError("E_BRIDGE_FAILED", "写入桥接临时文件失败。", 500, "")
	}

	inputFormat := format.BridgeInput
	if ext == "prt" {
		if v := strings.TrimSpace(os.Getenv("CX_BRIDGE_PRT_FORMAT")); v != "" {
			inputFormat = v
		}
	}

	var cmd *exec.Cmd
	if bridge.Kind == "custom" {
		tokens, err := TokenizeCommand(strings.TrimSpace(os.Getenv("CX_BRIDGE_CMD")))
		if err != nil {
			return err
		}
		vars := map[string]string{
			"input": inFile, "output": outFile, "format": inputFormat,
			"ext": ext, "sourceFormat": format.Label, "dir": workDir,
			"outputFormat": outCode, "outputExt": outFormat.Ext,
		}
		for i, token := range tokens {
			tokens[i] = bridgeVarRe.ReplaceAllStringFunc(token, func(match string) string {
				return vars[strings.Trim(match, "{}")]
			})
		}
		cmd = exec.Command(tokens[0], tokens[1:]...)
		cmd.Dir = workDir
	} else {
		bin := strings.TrimSpace(os.Getenv("CX_CROSSMANAGER_CMD"))
		if bin == "" {
			bin = findOnPath([]string{"dtk_CrossManagerCmd_x64.exe", "dtk_CrossManagerCmd.exe", "dtk_CrossManagerCmd"})
		}
		dir := filepath.Dir(bin)
		config := os.Getenv("CX_CROSSMANAGER_CONFIG")
		if config == "" {
			config = filepath.Join(dir, "dtkConfig.dtk")
		}
		schema := os.Getenv("CX_CROSSMANAGER_SCHEMA")
		if schema == "" {
			schema = filepath.Join(dir, "schema")
		}
		// 文档记载的参数顺序：[输入文件] [输出文件] [配置文件] [schema 目录] [输入格式] [输出格式]
		cmd = exec.Command(bin, inFile, outFile, config, schema, inputFormat, outCode)
		cmd.Dir = workDir
	}
	var stderr, stdout bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		hint := summarizeBridgeOutput(stderr.String())
		if hint == "" {
			hint = summarizeBridgeOutput(stdout.String())
		}
		if hint == "" {
			hint = failedBridgeHint
		}
		return newError("E_BRIDGE_FAILED", fmt.Sprintf("桥接命令执行失败：%v", err), 500, hint)
	}

	stat, err := os.Stat(outFile)
	if err != nil || stat.Size() < 64 {
		return newError("E_BRIDGE_FAILED", fmt.Sprintf("桥接引擎已结束，但没有生成有效的 %s 文件。", outFormat.Label), 500,
			failedBridgeHint+" 另请确认当前 CrossManager 为 Advanced 版（CLI 为其功能），且输入/输出格式名称与已安装版本一致。")
	}
	out, err := os.ReadFile(outFile)
	if err != nil {
		return newError("E_BRIDGE_FAILED", "读取桥接输出失败。", 500, "")
	}
	if err := os.WriteFile(tempOutputPath, out, 0o644); err != nil {
		return newError("E_BRIDGE_FAILED", "保存桥接输出失败。", 500, "")
	}
	return nil
}

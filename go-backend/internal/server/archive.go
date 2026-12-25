package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"openshapebridge/internal/config"
	"openshapebridge/internal/engine"
)

var nestedArchiveExts = map[string]bool{
	"zip": true, "rar": true, "7z": true,
	"tar": true, "gz": true, "bz2": true, "xz": true,
}

type archiveEntry struct {
	Name      string
	Folder    bool
	Size      int64
	Encrypted bool
	Data      []byte
}

// safeEntryName 校验压缩包内条目路径，阻止 ../ 与绝对路径穿越。
func safeEntryName(raw string) (string, error) {
	name := strings.ReplaceAll(raw, "\\", "/")
	name = strings.TrimPrefix(name, "./")
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, ":/") {
		return "", engine.NewError("E_ARCHIVE_UNSAFE_PATH", "压缩包包含不安全的文件路径，已拒绝处理。", 400,
			"请重新打包，确保包内不含相对上级目录或绝对路径。")
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." || part == "." {
			return "", engine.NewError("E_ARCHIVE_UNSAFE_PATH", "压缩包包含不安全的文件路径，已拒绝处理。", 400,
				"请重新打包，确保包内不含相对上级目录或绝对路径。")
		}
	}
	return name, nil
}

func validateArchiveEntries(entries []archiveEntry) ([]archiveEntry, error) {
	var files []archiveEntry
	for _, e := range entries {
		if !e.Folder {
			files = append(files, e)
		}
	}
	if len(files) == 0 {
		return nil, engine.NewError("E_ARCHIVE_EMPTY", "压缩包内没有可转换的文件。", 400,
			"请确认压缩包中包含 STL、IGES 或其他受支持的模型文件。")
	}
	for _, e := range files {
		if e.Encrypted {
			return nil, engine.NewError("E_ARCHIVE_ENCRYPTED", "压缩包已加密或包含加密条目，无法读取，请检查文件是否设有密码。", 400,
				"首期不支持加密压缩包，请解压后再单独上传模型文件。")
		}
	}
	if len(files) > config.MaxArchiveFiles {
		return nil, engine.NewError("E_ARCHIVE_TOO_MANY_FILES",
			fmt.Sprintf("压缩包内共有 %d 个文件，超过 %d 个上限。", len(files), config.MaxArchiveFiles), 400,
			"请精简压缩包内容，或解压后分批上传。")
	}
	var total int64
	for _, e := range files {
		ext := engine.ExtOf(e.Name)
		if nestedArchiveExts[ext] {
			return nil, engine.NewError("E_ARCHIVE_NESTED", "压缩包内包含嵌套压缩包，当前不支持递归解压。", 400,
				"请先解压嵌套包，再单独上传其中的模型文件。")
		}
		if e.Size > config.MaxFileBytes {
			return nil, engine.NewError("E_FILE_TOO_LARGE",
				fmt.Sprintf("压缩包内「%s」超过单文件 %d MB 上限。", filepath.Base(e.Name), config.MaxFileMB), 413,
				"请压缩或拆分该模型后重试。")
		}
		total += e.Size
		if total > config.MaxArchiveTotalBytes {
			return nil, engine.NewError("E_ARCHIVE_TOO_LARGE",
				fmt.Sprintf("压缩包解压后的总大小超过 %d MB 安全上限。", config.MaxArchiveTotalBytes/1024/1024), 413,
				"请分批打包后上传。")
		}
	}
	return files, nil
}

func readZipEntries(archivePath string) ([]archiveEntry, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return nil, engine.NewError("E_ARCHIVE_CORRUPTED", "压缩包无法读取，请检查文件是否损坏、设有密码或格式不受支持。", 400,
			"可尝试重新打包为标准 ZIP 或 7Z 格式后上传。")
	}
	defer zr.Close()
	var entries []archiveEntry
	for _, f := range zr.File {
		name, err := safeEntryName(f.Name)
		if err != nil {
			return nil, err
		}
		e := archiveEntry{
			Name: name, Folder: f.FileInfo().IsDir(),
			Size: int64(f.UncompressedSize64), Encrypted: f.Flags&0x1 != 0,
		}
		if !e.Folder && !e.Encrypted {
			rc, err := f.Open()
			if err != nil {
				return nil, engine.NewError("E_ARCHIVE_CORRUPTED", "ZIP 条目读取失败，文件可能已损坏或已加密。", 400, "")
			}
			if e.Size > config.MaxFileBytes {
				_ = rc.Close()
				return nil, engine.NewError("E_FILE_TOO_LARGE",
					fmt.Sprintf("压缩包内「%s」超过单文件 %d MB 上限。", filepath.Base(name), config.MaxFileMB), 413, "")
			}
			buf := new(bytes.Buffer)
			_, err = buf.ReadFrom(rc)
			_ = rc.Close()
			if err != nil {
				return nil, engine.NewError("E_ARCHIVE_CORRUPTED", "ZIP 解压失败，文件可能已损坏或已加密。", 400, "")
			}
			e.Data = buf.Bytes()
			e.Size = int64(len(e.Data))
		}
		entries = append(entries, e)
	}
	return entries, nil
}

func find7za() string {
	if p := strings.TrimSpace(os.Getenv("CX_7ZA_CMD")); p != "" {
		return p
	}
	exe, err := os.Executable()
	if err == nil {
		for _, candidate := range []string{"7za.exe", "7zz.exe", filepath.Join("tools", "7za.exe")} {
			p := filepath.Join(filepath.Dir(exe), candidate)
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	if wd, err := os.Getwd(); err == nil {
		for _, candidate := range []string{
			filepath.Join(wd, "tools", "7za.exe"),
			filepath.Join(wd, "node_modules", "7zip-bin", "win", "x64", "7za.exe"),
		} {
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		for _, name := range []string{"7za.exe", "7zz.exe", "7z.exe"} {
			p := filepath.Join(dir, name)
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	return ""
}

func run7za(args ...string) (string, error) {
	bin := find7za()
	if bin == "" {
		return "", engine.NewError("E_ARCHIVE_ENGINE", "未找到本机 7-Zip 解包组件，无法处理 RAR / 7Z。", 500,
			"请安装 7-Zip 或将 7za.exe 放在程序同目录，或通过 CX_7ZA_CMD 指定路径；ZIP 压缩包无需外部组件。")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", engine.NewError("E_ARCHIVE_TIMEOUT", "压缩包读取超时，可能文件过大或已损坏。", 408,
				"请精简压缩包内容后重试。")
		}
		return stdout.String(), engine.NewError("E_ARCHIVE_CORRUPTED", "压缩包解压失败，文件可能已损坏或包含不支持的压缩算法。", 400,
			"请重新打包后重试；首期不支持加密压缩包。")
	}
	return stdout.String(), nil
}

// parse7zList 解析 `7za l -slt -ba` 的技术清单输出；以 "Path = " 作为条目边界。
func parse7zList(output string) ([]archiveEntry, error) {
	text := strings.ReplaceAll(output, "\r\n", "\n")
	var entries []archiveEntry
	for _, chunk := range strings.Split(text, "Path = ")[1:] {
		nl := strings.IndexByte(chunk, '\n')
		name := strings.TrimSpace(chunk)
		if nl >= 0 {
			name = strings.TrimSpace(chunk[:nl])
		}
		if name == "" {
			continue
		}
		safe, err := safeEntryName(name)
		if err != nil {
			return nil, err
		}
		fields := map[string]string{}
		if nl >= 0 {
			for _, line := range strings.Split(chunk[nl+1:], "\n") {
				if eq := strings.Index(line, " = "); eq > 0 {
					fields[strings.TrimSpace(line[:eq])] = strings.TrimSpace(line[eq+3:])
				}
			}
		}
		size := int64(0)
		fmt.Sscanf(fields["Size"], "%d", &size)
		entries = append(entries, archiveEntry{
			Name: safe, Folder: fields["Folder"] == "+", Size: size,
			Encrypted: fields["Encrypted"] == "+",
		})
	}
	return entries, nil
}

func read7zaEntries(archivePath string) ([]archiveEntry, error) {
	listing, err := run7za("l", "-slt", "-ba", archivePath)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(listing, "Path =") {
		return nil, engine.NewError("E_ARCHIVE_CORRUPTED", "压缩包无法读取，请检查文件是否损坏、设有密码或格式不受支持。", 400,
			"可尝试重新打包为标准 ZIP 或 7Z 格式后上传。")
	}
	entries, err := parse7zList(listing)
	if err != nil {
		return nil, err
	}
	files, err := validateArchiveEntries(entries)
	if err != nil {
		return nil, err
	}
	staging, err := os.MkdirTemp("", "cx_arc_")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(staging)
	if _, err := run7za("x", "-y", "-bd", "-o"+staging, archivePath); err != nil {
		return nil, err
	}
	for i := range files {
		target := filepath.Join(staging, filepath.FromSlash(files[i].Name))
		data, err := os.ReadFile(target)
		if err != nil {
			return nil, engine.NewError("E_ARCHIVE_CORRUPTED",
				fmt.Sprintf("压缩包内缺少文件「%s」，可能已损坏。", filepath.Base(files[i].Name)), 400, "")
		}
		if int64(len(data)) > config.MaxFileBytes {
			return nil, engine.NewError("E_FILE_TOO_LARGE",
				fmt.Sprintf("压缩包内「%s」超过单文件 %d MB 上限。", filepath.Base(files[i].Name), config.MaxFileMB), 413, "")
		}
		files[i].Data = data
		files[i].Size = int64(len(data))
	}
	return files, nil
}

func registerExtracted(m *Manager, files []archiveEntry, archiveName string) ([]map[string]any, []map[string]any) {
	registered := make([]map[string]any, 0, len(files))
	rejected := make([]map[string]any, 0)
	for _, item := range files {
		displayName := filepath.Base(item.Name)
		format, ok := engine.FormatForFilename(displayName)
		if !ok {
			rejected = append(rejected, map[string]any{
				"name": displayName, "size": item.Size, "code": "E_UNSUPPORTED_FORMAT",
				"reason": fmt.Sprintf("压缩包内不支持 .%s 格式", engine.ExtOf(displayName)),
			})
			continue
		}
		if item.Size == 0 {
			rejected = append(rejected, map[string]any{
				"name": displayName, "size": 0, "code": "E_EMPTY_FILE",
				"reason": "压缩包内该文件为空，没有可转换的几何数据",
			})
			continue
		}
		if item.Size > config.MaxFileBytes {
			rejected = append(rejected, map[string]any{
				"name": displayName, "size": item.Size, "code": "E_FILE_TOO_LARGE",
				"reason": fmt.Sprintf("超过单文件 %d MB 上限", config.MaxFileMB),
			})
			continue
		}
		id := newID()
		finalPath := filepath.Join(m.UploadsDir(), id+"."+engine.ExtOf(displayName))
		if err := os.WriteFile(finalPath, item.Data, 0o644); err != nil {
			rejected = append(rejected, map[string]any{
				"name": displayName, "size": item.Size, "code": "E_UPLOAD_FAILED",
				"reason": "保存到本机暂存目录失败",
			})
			continue
		}
		sum := sha256.Sum256(item.Data)
		rec := m.RegisterFile(&FileRecord{
			ID: id, Name: displayName, Ext: engine.ExtOf(displayName),
			FormatKey: format.Key, FormatLabel: format.Label,
			Size: item.Size, SHA256: hex.EncodeToString(sum[:]),
			InputPath: finalPath, CreatedAt: nowMs(),
		})
		registered = append(registered, m.ToPublicFile(rec))
	}
	return registered, rejected
}

// ExtractArchive 解包 ZIP / RAR / 7Z，逐项校验并登记为普通上传文件。
func ExtractArchive(m *Manager, archivePath, archiveName string) ([]map[string]any, []map[string]any, error) {
	ext := engine.ExtOf(archiveName)
	if !engine.ARCHIVE_EXTS[ext] {
		return nil, nil, engine.NewError("E_ARCHIVE_UNSUPPORTED",
			fmt.Sprintf("不支持的压缩包格式「.%s」。", ext), 415, "当前支持 ZIP、RAR、7Z 压缩包。")
	}
	var entries []archiveEntry
	var err error
	if ext == "zip" {
		entries, err = readZipEntries(archivePath)
	} else {
		entries, err = read7zaEntries(archivePath)
	}
	if err != nil {
		return nil, nil, err
	}
	files, err := validateArchiveEntries(entries)
	if err != nil {
		return nil, nil, err
	}
	registered, rejected := registerExtracted(m, files, archiveName)
	return registered, rejected, nil
}

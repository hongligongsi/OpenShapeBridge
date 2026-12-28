// archive.go 实现压缩包导入：把用户拖进来的 ZIP / RAR / 7Z 解开，把里面受支持的模型文件当作
// 一个个「刚上传的文件」登记进暂存区，之后它们与普通上传走完全相同的转换流程。
//
// 安全模型（压缩包是不可信输入，每一条都在防一种真实攻击）：
//   - 路径穿越（safeEntryName）：条目名含 ../ 或绝对路径 → 拒绝。否则解压可能覆盖任意文件。
//   - 压缩炸弹（validateArchiveEntries）：解压后总字节 > MaxArchiveTotalBytes → 拒绝。否则 1 MB 的包能撑爆磁盘。
//   - 单文件超限：条目 > MaxFileBytes → 拒绝，与普通上传的上限一致。
//   - 加密（Encrypted 标志）：拒绝。不接触明文口令，也不尝试解密。
//   - 嵌套压缩包：拒绝。递归解压是炸弹的另一种形态，也超出「一层目录」的用户预期。
//   - 数量上限：> MaxArchiveFiles → 拒绝，避免一次导入把队列撑爆。
//
// 两类失败的粒度不同，这很重要：
//   - 整包级（上面这些）→ 返回 error，HTTP 响应就是错误，什么都不登记。
//   - 条目级（格式不支持、空文件、写盘失败）→ 进 rejected 列表，其他条目照常登记。
//     用户看到「解出 3 个文件，另有 2 个未加入队列」，而不是因为一个 readme.txt 整包失败。
//
// ZIP 用 Go 标准库 archive/zip，无外部依赖；RAR / 7Z 要调 7za.exe（见 find7za / run7za）。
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

// nestedArchiveExts 列出全部被视为「嵌套压缩包」的扩展名。比 ARCHIVE_EXTS 多了 tar / gz / bz2 / xz：
// 这些格式本软件根本不支持导入，但出现在包里同样意味着用户试图递归压缩，统一拒绝并提示「请先解压」。
var nestedArchiveExts = map[string]bool{
	"zip": true, "rar": true, "7z": true,
	"tar": true, "gz": true, "bz2": true, "xz": true,
}

// archiveEntry 是解包过程中一个条目的中间表示，与具体压缩格式无关（ZIP 与 7za 两条路径都产出它）。
//   - Name：经 safeEntryName 清洗后的包内相对路径（可能含子目录，如 "models/gear.stl"）。
//   - Folder：是否目录条目。目录本身不登记，只是用来跳过。
//   - Size：未压缩大小（来自包头声明，实际读出后会用真实长度覆盖）。
//   - Encrypted：条目是否加密。
//   - Data：条目内容。ZIP 路径在 readZipEntries 里就读出来；7za 路径先解到临时目录再读回。
type archiveEntry struct {
	Name      string
	Folder    bool
	Size      int64
	Encrypted bool
	Data      []byte
}

// safeEntryName 校验压缩包内条目路径，阻止 ../ 与绝对路径穿越。
// 接受 "folder/file.stl" 这样的多级相对路径（返回原样，调用方只用 Base 部分命名），
// 拒绝 "../x"、"/etc/x"、"C:/x"、"a/./b"、"a/../b"。统一把反斜杠换成正斜杠再检查，
// 因为 Windows 制作的 zip 可能用反斜杠分隔。返回 E_ARCHIVE_UNSAFE_PATH（400）。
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

// validateArchiveEntries 对解出的全部条目做整包级校验，返回其中的文件条目（去掉目录）。
// 任一检查不通过即返回 error，整个压缩包被拒绝——这些条件没有「部分成功」的余地。
// 检查顺序按「越便宜越先」：先看数量与加密标志（只读包头），再看大小（也是包头声明值）。
//
// 可能的错误：E_ARCHIVE_EMPTY、E_ARCHIVE_ENCRYPTED、E_ARCHIVE_TOO_MANY_FILES、
// E_ARCHIVE_NESTED、E_FILE_TOO_LARGE（单个条目）、E_ARCHIVE_TOO_LARGE（总量）。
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

// readZipEntries 用标准库读取 ZIP 的全部条目及其内容。
// 只信包头里的声明值做初步校验，真正读出的内容会再按 MaxFileBytes 检查一次——
// 声明大小可以伪造，但实际读出的字节数不会。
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
		// 后三个无扩展名的名称供 Linux / macOS 使用（Docker 镜像内是 /usr/bin/7za）。
		for _, name := range []string{"7za.exe", "7zz.exe", "7z.exe", "7za", "7zz", "7z"} {
			p := filepath.Join(dir, name)
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	return ""
}

// run7za 执行一次 7za 命令并返回标准输出。
// 超时 120 秒：恶意或损坏的压缩包可能让 7za 卡住，不能让它无限期占着这个请求。
// 失败时区分超时（E_ARCHIVE_TIMEOUT，408）与其他（E_ARCHIVE_CORRUPTED，400，stdout 原样带回去供排查）。
// 找不到 7za.exe 时由 find7za 返回空串，这里报 E_ARCHIVE_ENGINE 并提示用户安装或指定路径。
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
//
// 7za 的 -slt（show technical listing）输出是「字段 = 值」的纯文本块，每个条目一块：
//
//	Path = models/gear.stl
//	Size = 12345
//	Folder = -
//	Encrypted = -
//
// 没有可靠的块分隔符，但每个块必以 "Path = " 开头，所以按它切分；切出的每段从 "Path = " 之后到
// 第一个换行是路径，剩余行是字段。Folder / Encrypted 的值 "+" 表示是、"-" 表示否。
// 这是一种脆弱的文本协议——7-Zip 改输出格式就会坏——但 7za 没有结构化输出模式，只能如此。
// 解析不出任何条目时返回空切片（调用方 read7zaEntries 会把「输出里没有 Path =」判为损坏）。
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

// read7zaEntries 处理 RAR / 7Z：先列清单、校验，再真正解压到临时目录读回。
//
// 为什么不像 ZIP 那样直接读：7za 没有库接口，只能走命令行；而「先列清单再解压」让整包级校验
// （数量、嵌套、总大小）在解压之前就能拦下大多数恶意包，不必先把炸弹解出来。
//
// 解压目标是一个随机的系统临时目录（defer RemoveAll），解完只读回校验通过的文件进内存，
// 临时目录随即删除。这是 RAR / 7Z 比 ZIP 多一次磁盘往返的代价。
// 读回后再按真实字节数检查一次单文件上限（清单里的 Size 是声明值）。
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

// registerExtracted 把解出的每个文件登记为暂存文件，这是「部分成功」语义的落点。
//
// 对每个条目：按扩展名识别格式 → 不支持的进 rejected（E_UNSUPPORTED_FORMAT）→ 空文件进 rejected
// → 写到 uploads/<随机id>.<ext>（与普通上传完全相同的落盘方式，用随机 id 而不是包内文件名）
// → 算 SHA-256 → RegisterFile 登记 → 进 registered。
//
// 包内路径的目录部分被丢弃，只用 Base 作为显示名（"models/gear.stl" → "gear.stl"）：
// 暂存区是扁平的，同名文件靠随机 id 区分，不会互相覆盖。
// 单个条目写盘失败不影响其他条目，进 rejected 即可。
//
// 返回两个切片：可转换文件的公开记录（前端会为每个创建任务）与被拒绝条目的说明（前端显示在「未加入队列」）。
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
//
// 参数：archivePath 是已落盘的压缩包路径（调用方 handleArchive 负责上传与事后删除）；
// archiveName 只用来取扩展名决定走哪条路径。
//
// 返回 registered（已登记、可创建任务的文件）与 rejected（被拒绝的条目及原因）；整包级失败返回 error。
// 调用方 handleArchive 把三者原样写进 HTTP 响应：{files, rejected} 或错误。
//
// 流程：按扩展名分发到 readZipEntries 或 read7zaEntries → validateArchiveEntries 整包校验
// → registerExtracted 逐项登记。注意 ZIP 路径在 readZipEntries 内部已经做过一遍单文件大小检查，
// validateArchiveEntries 是第二道，两道都用是为了让 7za 路径与 ZIP 路径的校验口径一致。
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

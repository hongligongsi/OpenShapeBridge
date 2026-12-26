"""从编译好的 Go 可执行文件出发，装配 OpenCascade 最小运行期 DLL 集合。

原理：解析 PE 导入表，逐层补齐缺失 DLL；缺失项通过 MSYS2 的
ucrt64.files / ucrt64.db 数据库反查所属包，按需下载并只解压目标 DLL，
避免把 ffmpeg / vtk 等整包内容全部带进交付目录。

用法（默认路径可用环境变量覆盖）：
  python scripts/assemble-runtime.py <exe> <out_bin_dir>
环境变量：
  OBJDUMP   MinGW objdump.exe
  ZSTD      zstd.exe（解压 .pkg.tar.zst 流）
  OCCT_BIN  MSYS2 OpenCascade 的 ucrt64/bin
  MINGW_BIN MinGW-w64 的 bin（提供 libgcc/libstdc++/libwinpthread）
  MSYS2_MIRROR  ucrt64 仓库镜像前缀
"""
import os
import re
import shutil
import subprocess
import sys
import tarfile
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
TOOLS = os.environ.get("RUNTIME_TOOLS_DIR", os.path.join(HERE, ".runtime-tools"))
FILES_DB_DIR = os.path.join(TOOLS, "ucrt64_files_db")
PKG_DB_DIR = os.path.join(TOOLS, "ucrt64_db")
CACHE_DIR = os.path.join(TOOLS, "pkg_cache")
MIRROR = os.environ.get("MSYS2_MIRROR", "https://mirrors.tuna.tsinghua.edu.cn/msys2/mingw/ucrt64")
ZSTD = os.environ.get("ZSTD", os.path.join(TOOLS, "zstd.exe"))
OBJDUMP = os.environ.get("OBJDUMP", "objdump.exe")
OCCT_BIN = os.environ.get("OCCT_BIN", "")
MINGW_BIN = os.environ.get("MINGW_BIN", "")
SYSTEM32 = os.path.join(os.environ.get("WINDIR", r"C:\Windows"), "System32")
PKGS = {}


def parse_desc(path):
    """解析 pacman 的 desc 文件为 {字段: 值}。"""
    with open(path, "r", encoding="utf-8") as fh:
        lines = [ln.rstrip("\n") for ln in fh]
    out = {}
    i = 0
    while i < len(lines):
        if not re.fullmatch(r"%[A-Z0-9]+%", lines[i]):
            i += 1
            continue
        key = lines[i].strip("%")
        vals = []
        j = i + 1
        while j < len(lines) and lines[j] != "" and not re.fullmatch(r"%[A-Z0-9]+%", lines[j]):
            vals.append(lines[j])
            j += 1
        out[key] = " ".join(vals).strip()
        i = j
    return out


def load_pkg_db():
    """包名 -> {file}，用于定位要下载的 .pkg.tar.zst。"""
    pkgs = {}
    for dirpath, _dirs, files in os.walk(PKG_DB_DIR):
        if "desc" in files:
            d = parse_desc(os.path.join(dirpath, "desc"))
            if d.get("NAME"):
                pkgs[d["NAME"]] = {"file": d.get("FILENAME", "")}
    return pkgs


def load_file_db():
    """DLL 文件名(小写) -> 所属包目录名。"""
    mapping = {}
    for dirpath, _dirs, files in os.walk(FILES_DB_DIR):
        if "files" not in files:
            continue
        pkgdir = os.path.basename(dirpath)
        with open(os.path.join(dirpath, "files"), "r", encoding="utf-8") as fh:
            for line in fh:
                line = line.strip()
                if "/bin/" in line and line.lower().endswith(".dll"):
                    name = os.path.basename(line).lower()
                    # 同名 DLL 可能出现在多个包（如 oce 与 opencascade），取目录名更大者（版本更新）
                    prev = mapping.get(name)
                    if prev is None or pkgdir > prev:
                        mapping[name] = pkgdir
    return mapping


def package_name_from_dir(dirname):
    """把 pacman 目录名（名-版本-发布）还原成包名。"""
    marker = "-x86_64-"
    idx = dirname.find(marker)
    if idx < 0:
        return dirname
    rest = dirname[idx + len(marker):].split("-")
    if len(rest) <= 2:
        return dirname
    return dirname[:idx + len(marker)] + "-".join(rest[:-2])


def copy_if_needed(src, dst):
    """已存在且大小一致的 DLL 不覆盖，避免占用中的运行期文件触发 PermissionError。"""
    if os.path.exists(dst) and os.path.getsize(dst) == os.path.getsize(src):
        return
    shutil.copyfile(src, dst)


def imports_of(path):
    """读取 PE 导入表中的 DLL 名称。"""
    res = subprocess.run([OBJDUMP, "-p", path], capture_output=True, text=True, errors="ignore")
    return [m.group(1) for m in re.finditer(r"DLL Name:\s*(\S+)", res.stdout)]


def find_local(name, dirs):
    """按目录顺序查找已存在的 DLL。"""
    for d in dirs:
        if not d:
            continue
        p = os.path.join(d, name)
        if os.path.exists(p):
            return p
    return None


def fetch_pkg_dlls(pkg_name, wanted, out_bin):
    """下载 pkg_name 并只解压 wanted 集合内的 DLL。

    让 zstd 把解压流输出到管道、交给 tarfile 流式读取，不落地 .tar 临时文件。
    """
    info = PKGS.get(pkg_name)
    if not info:
        print("WARN unknown package %s" % pkg_name, flush=True)
        return False
    fname = info["file"]
    zst = os.path.join(CACHE_DIR, fname)
    if not os.path.exists(zst):
        print("GET %s" % fname, flush=True)
        try:
            urllib.request.urlretrieve(MIRROR + "/" + fname, zst)
        except Exception as exc:  # noqa: BLE001
            print("FAIL %s %s" % (fname, exc), flush=True)
            return False
    proc = subprocess.Popen([ZSTD, "-d", "-c", zst], stdout=subprocess.PIPE)
    got = 0
    try:
        with tarfile.open(fileobj=proc.stdout, mode="r|") as tf:
            for member in tf:
                if not member.isfile() or not member.name.startswith("ucrt64/bin/"):
                    continue
                base = os.path.basename(member.name)
                if base.lower() not in wanted:
                    continue
                src = tf.extractfile(member)
                if src is None:
                    continue
                with open(os.path.join(out_bin, base), "wb") as out:
                    out.write(src.read())
                got += 1
    finally:
        proc.stdout.close()
        proc.wait()
    return got > 0


def main():
    global PKGS
    if len(sys.argv) < 3:
        print(__doc__)
        return
    exe, out_bin = sys.argv[1], sys.argv[2]
    if not os.path.isdir(FILES_DB_DIR) or not os.path.isdir(PKG_DB_DIR):
        print("请先把 MSYS2 的 ucrt64.files 解压到 %s，ucrt64.db 解压到 %s" % (FILES_DB_DIR, PKG_DB_DIR))
        return
    os.makedirs(out_bin, exist_ok=True)
    os.makedirs(CACHE_DIR, exist_ok=True)

    PKGS = load_pkg_db()
    file_map = load_file_db()
    print("DB packages=%d dlls=%d" % (len(PKGS), len(file_map)), flush=True)

    # 编译器运行库先拷进来，OCCT 与 CGO 代码都依赖它们
    for n in ("libgcc_s_seh-1.dll", "libstdc++-6.dll", "libwinpthread-1.dll"):
        src = os.path.join(MINGW_BIN, n)
        if MINGW_BIN and os.path.exists(src):
            copy_if_needed(src, os.path.join(out_bin, n))

    seen, unknown, queue, rounds = set(), set(), [exe], 0
    while queue and rounds < 40:
        rounds += 1
        next_queue, need = [], {}
        for path in queue:
            for dep in imports_of(path):
                low = dep.lower()
                if low in seen or low.startswith("api-ms-") or low.startswith("ext-ms-"):
                    continue
                seen.add(low)
                local = find_local(dep, [out_bin, OCCT_BIN, MINGW_BIN])
                if local:
                    dst = os.path.join(out_bin, os.path.basename(local))
                    if os.path.abspath(local).lower() != os.path.abspath(dst).lower():
                        # 本地 OCCT/MinGW 目录里的库拷进交付目录，保证 dist 自包含
                        copy_if_needed(local, dst)
                    next_queue.append(dst)
                    continue
                pkgdir = file_map.get(low)
                if not pkgdir:
                    unknown.add(dep)
                    continue
                need.setdefault(package_name_from_dir(pkgdir), set()).add(low)
        for pkg_name, wanted in need.items():
            if fetch_pkg_dlls(pkg_name, wanted, out_bin):
                for low in wanted:
                    p = find_local(low, [out_bin])
                    if p:
                        next_queue.append(p)
        print("round %d: checked=%d new=%d" % (rounds, len(queue), len(next_queue)), flush=True)
        queue = next_queue

    dlls = os.listdir(out_bin)
    total = sum(os.path.getsize(os.path.join(out_bin, f)) for f in dlls)
    print("ROUNDS=%d DLLS=%d SIZE=%.1fMB" % (rounds, len(dlls), total / 1024 / 1024))
    if unknown:
        print("UNRESOLVED: %s" % ", ".join(sorted(unknown)))


if __name__ == "__main__":
    main()

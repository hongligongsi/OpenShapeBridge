// ---------------------------------------------------------------------------
// openNURBS 的 MinGW-w64 兼容层
//
// 背景：openNURBS（https://github.com/mcneel/opennurbs）官方只支持 MSVC / clang / gcc(Linux)。
// 在 Windows 上用 MinGW-w64 编译时，它把编译器识别为「既不是 MSVC 也不是 Linux gcc」，
// 于是一部分 Windows 专用代码路径落到了从来没有人在 MinGW 上编译过的分支里，缺少下面这几个函数。
//
// 用法：scripts/build-opennurbs.ps1 编译 openNURBS 的每个源文件时都通过 `g++ -include 本文件`
// 强制包含它，并在命令行上定义 ON_COMPILER_MSC（让库走 Windows/MSVC 的代码路径）。
// 本文件只补「UCRT 已经实现、只是名字或参数顺序不同」的函数，不改变 openNURBS 的任何逻辑；
// 真正需要改动的 MSVC 私有语法（opennurbs_internal_defines.h 里的 `L#c`）由构建脚本做精确的单行替换。
//
// 这里全部是 C++ 的 inline 函数（openNURBS 的源文件都是 .cpp），不会在静态库里引入多余符号。
// ---------------------------------------------------------------------------
#ifndef OPENSHAPEBRIDGE_OPENNURBS_MINGW_COMPAT_H
#define OPENSHAPEBRIDGE_OPENNURBS_MINGW_COMPAT_H

#if defined(__MINGW32__) || defined(__MINGW64__)

#include <cstdarg>
#include <cstdio>
#include <locale.h>

// MinGW defines WIN32 for x64 too. openNURBS' MSVC x64 guard expects the
// Microsoft header to have already included windows.h before it undefines it.
#if defined(__MINGW32__)
#ifndef WIN32
#define WIN32 1
#endif
#ifndef WIN64
#define WIN64 1
#endif
#include <windows.h>
#endif

// ---------------------------------------------------------------------------
// C11 风格的「带区域参数」的格式化 / 解析函数。
//
// opennurbs_locale.cpp 与 opennurbs_string_format.cpp 在 Windows 分支里调用的是 C11 的名字与参数顺序：
//     int  sprintf_l(char* buf, _locale_t loc, const char* fmt, ...);
//     int snprintf_l(char* buf, size_t count, _locale_t loc, const char* fmt, ...);
//     int vsnprintf_l(char* buf, size_t count, _locale_t loc, const char* fmt, va_list ap);
//     int   sscanf_l(const char* s, _locale_t loc, const char* fmt, ...);
// 即「区域句柄排在格式串之前」。MSVC 自己的 `_sprintf_l` 等函数则是「格式串在前、区域句柄在后」，
// 所以不能简单用宏把 sprintf_l 映射成 _sprintf_l——参数会按错误顺序传进去，
// 表现为数字解析结果随机错误而不是编译错误，极难排查。这里按 C11 的签名写包装函数，内部再调整顺序。
// ---------------------------------------------------------------------------

// vsnprintf_l 的实现：UCRT 的 _vsnprintf_l 在缓冲区不够时返回 -1（而不是 C99 要求的「所需长度」），
// 这里补上这个差异——调用方（ON_String::Format 一类）正是靠「先用空缓冲区量长度」来分配内存的，
// 返回 -1 会让它们以为格式化失败。
inline int osb_vsnprintf_l(char* buffer, size_t count, _locale_t locale, const char* format, va_list args)
{
  int written = _vsnprintf_l(buffer, count, format, locale, args);
  if (written < 0 && count > 0)
  {
    // 缓冲区被截断：重新量一次所需长度。va_list 只能被消费一次，必须先复制再传给下一次调用。
    va_list measure;
    va_copy(measure, args);
    written = _vscprintf_l(format, locale, measure);
    va_end(measure);
  }
  return written;
}

inline int vsnprintf_l(char* buffer, size_t count, _locale_t locale, const char* format, va_list args)
{
  return osb_vsnprintf_l(buffer, count, locale, format, args);
}

inline int snprintf_l(char* buffer, size_t count, _locale_t locale, const char* format, ...)
{
  va_list args;
  va_start(args, format);
  const int written = osb_vsnprintf_l(buffer, count, locale, format, args);
  va_end(args);
  return written;
}

inline int sprintf_l(char* buffer, _locale_t locale, const char* format, ...)
{
  va_list args;
  va_start(args, format);
  const int written = _vsprintf_l(buffer, format, locale, args);
  va_end(args);
  return written;
}

inline int sscanf_l(const char* source, _locale_t locale, const char* format, ...)
{
  va_list args;
  va_start(args, format);
  const int parsed = _vsscanf_l(source, format, locale, args);
  va_end(args);
  return parsed;
}

#endif // __MINGW32__ || __MINGW64__

#endif // OPENSHAPEBRIDGE_OPENNURBS_MINGW_COMPAT_H

# ============================================================
#  OpenShapeBridge 一键启动脚本（Windows PowerShell）
#  由 start-openshapebridge.bat 调用，也可直接运行：
#    powershell -ExecutionPolicy Bypass -File scripts\start-openshapebridge.ps1 [-Port 5178] [-NoOpen]
#  行为：
#    1) 从指定端口（默认 5178）起探测第一个空闲端口
#    2) 启动 go-backend\dist\OpenShapeBridge.exe（前台，日志留在当前窗口）
#    3) 健康检查通过后自动用默认浏览器打开页面
#  注意：本文件为 UTF-8 with BOM，便于 Windows PowerShell 5.1 正确读取中文。
# ============================================================
param(
  [int]$Port = 5178,
  [switch]$NoOpen
)

$ErrorActionPreference = 'Stop'
$Root = Split-Path -Parent $PSScriptRoot
$Exe  = Join-Path $Root 'go-backend\dist\OpenShapeBridge.exe'

if (-not (Test-Path -LiteralPath $Exe)) {
  Write-Host "[错误] 找不到 $Exe" -ForegroundColor Red
  Write-Host '       请先在项目根目录执行：npm run build:go'
  exit 1
}

# 与程序自身规则一致：127.0.0.1 上连续尝试 12 个端口
$chosen = $null
for ($i = 0; $i -lt 12; $i++) {
  $candidate = $Port + $i
  $listener = $null
  try {
    $listener = New-Object System.Net.Sockets.TcpListener([System.Net.IPAddress]::Loopback, $candidate)
    $listener.Start()
    $listener.Stop()
    $chosen = $candidate
    break
  } catch {
    if ($listener) { try { $listener.Stop() } catch {} }
  }
}
if (-not $chosen) {
  Write-Host "[错误] $Port 起连续 12 个端口均被占用，请用 -Port 指定其他端口。" -ForegroundColor Red
  exit 1
}

$Url = "http://127.0.0.1:$chosen/"
Write-Host ''
Write-Host "  正在启动 OpenShapeBridge ... 地址 $Url" -ForegroundColor Cyan
Write-Host ''

# 让服务监听我们已确认空闲的端口
$env:PORT = [string]$chosen

# 前台启动：日志直接打印到当前窗口，Ctrl+C 可一并结束服务
$proc = Start-Process -FilePath $Exe -WorkingDirectory $Root -NoNewWindow -PassThru
if (-not $proc) {
  Write-Host '[错误] 启动 OpenShapeBridge.exe 失败。' -ForegroundColor Red
  exit 1
}

# 等待健康检查通过（最多约 30 秒），随后打开浏览器
if (-not $NoOpen) {
  $ready = $false
  for ($i = 0; $i -lt 60; $i++) {
    if ($proc.HasExited) { break }
    try {
      $r = Invoke-WebRequest -UseBasicParsing -Uri ($Url + 'api/health') -TimeoutSec 1
      if ($r.StatusCode -eq 200) { $ready = $true; break }
    } catch {}
    Start-Sleep -Milliseconds 500
  }
  if ($ready) { Start-Process $Url }
}

# 保持窗口附着在服务进程上，直到用户 Ctrl+C 或服务退出
$proc.WaitForExit()
$code = $proc.ExitCode
if ($code -ne 0) {
  Write-Host ''
  Write-Host "[提示] 服务已退出，退出码 $code" -ForegroundColor Yellow
}
exit $code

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
Write-Host '  正在启动 OpenShapeBridge ...' -ForegroundColor Cyan
Write-Host ''

# 让服务优先监听我们已确认空闲的端口（程序在端口被抢占时会自动往后顺延，最多 12 个）
$env:PORT = [string]$chosen

# 前台启动：日志直接打印到当前窗口，Ctrl+C 可一并结束服务
$proc = Start-Process -FilePath $Exe -WorkingDirectory $Root -NoNewWindow -PassThru
if (-not $proc) {
  Write-Host '[错误] 启动 OpenShapeBridge.exe 失败。' -ForegroundColor Red
  exit 1
}

# 等健康检查通过后打开浏览器。
# 端口以程序「实际监听」的为准：从候选端口起探测最多 12 个端口，并用 /api/health 返回的
# app 字段确认是本程序（避免把同端口上的其他服务误认成 OpenShapeBridge）。
# 不直接拿预选端口拼 URL，是因为程序遇到端口被抢占会顺延，预选值不一定等于实际值。
if (-not $NoOpen) {
  $actualPort = $null
  for ($i = 0; $i -lt 60 -and -not $actualPort; $i++) {
    if ($proc.HasExited) { break }
    for ($p = $chosen; $p -lt ($chosen + 12); $p++) {
      try {
        $r = Invoke-WebRequest -UseBasicParsing -Uri ("http://127.0.0.1:{0}/api/health" -f $p) -TimeoutSec 1
        if ($r.StatusCode -eq 200 -and $r.Content -match '"app"\s*:\s*"OpenShapeBridge"') {
          $actualPort = $p
          break
        }
      } catch {}
    }
    if (-not $actualPort) { Start-Sleep -Milliseconds 500 }
  }
  if ($actualPort) {
    $Url = "http://127.0.0.1:$actualPort/"
    Write-Host ''
    Write-Host "  已就绪，正在打开浏览器：$Url" -ForegroundColor Green
    Write-Host ''
    Start-Process $Url
  } else {
    Write-Host ''
    Write-Host '  [提示] 30 秒内未等到健康检查通过，请查看上方日志。' -ForegroundColor Yellow
  }
}

# 保持窗口附着在服务进程上，直到用户 Ctrl+C 或服务退出
$proc.WaitForExit()
$code = $proc.ExitCode
if ($code -ne 0) {
  Write-Host ''
  Write-Host "[提示] 服务已退出，退出码 $code" -ForegroundColor Yellow
}
exit $code

/**
 * OpenShapeBridge 本地服务入口。
 * 只监听 127.0.0.1；如果默认端口被占用，会自动顺延到下一个端口。
 */
import http from 'node:http';
import { spawn } from 'node:child_process';
import { createApp } from './app.mjs';
import { APP_NAME, APP_VERSION, HOST, DEFAULT_PORT, DATA_DIR, MAX_FILE_MB, RETENTION_HOURS } from './config.mjs';
import { resolveBridge } from './engine/bridge.mjs';

const app = createApp();
const manager = app.locals.manager;
const server = http.createServer(app);

function openBrowser(url) {
  try {
    let command, args;
    if (process.platform === 'win32') { command = 'cmd'; args = ['/c', 'start', '', url]; }
    else if (process.platform === 'darwin') { command = 'open'; args = [url]; }
    else { command = 'xdg-open'; args = [url]; }
    const child = spawn(command, args, { detached: true, stdio: 'ignore', windowsHide: true });
    child.on('error', () => {});
    child.unref();
  } catch { /* 自动打开失败不影响服务 */ }
}

function listen(port, remainingAttempts = 12) {
  const onError = (error) => {
    if (error.code === 'EADDRINUSE' && remainingAttempts > 0) {
      listen(port + 1, remainingAttempts - 1);
    } else {
      console.error(`无法启动本地服务：${error.message}`);
      process.exit(1);
    }
  };
  server.once('error', onError);
  server.listen(port, HOST, () => {
    server.removeListener('error', onError);
    const url = `http://${HOST}:${port}`;
    const bridge = resolveBridge(process.env);
    console.log('');
    console.log(`  ${APP_NAME} v${APP_VERSION}`);
    console.log(`  ─────────────────────────────────────────────`);
    console.log(`  本机地址   ${url}`);
    console.log(`  数据目录   ${DATA_DIR}`);
    console.log(`  隐私策略   仅本机回环 · 零上传 · 保留 ${RETENTION_HOURS} 小时 · 单文件上限 ${MAX_FILE_MB} MB`);
    console.log(`  原生桥接   ${bridge.configured ? bridge.detail : '未接入（SLDPRT / SLDASM / PRT / X_T / JT / SAT 需桥接引擎）'}`);
    console.log('');
    console.log('  按 Ctrl+C 停止服务。');
    console.log('');
    if (process.env.CX_OPEN === '1') openBrowser(url);
  });
}

listen(DEFAULT_PORT);

function shutdown() {
  try { manager.shutdown(); } catch { /* ignore */ }
  server.close(() => process.exit(0));
  setTimeout(() => process.exit(0), 1500).unref();
}
process.on('SIGINT', shutdown);
process.on('SIGTERM', shutdown);

/**
 * 默认启动入口：拉起 Go 版单二进制（go-backend/dist/OpenShapeBridge.exe）。
 *
 * 为什么还要这层 Node 包装：
 *   - 保持 `npm start` 体验不变（同一端口策略、同一数据目录约定、Ctrl+C 优雅退出）；
 *   - 兼容需要 Node 的旧版：`npm run start:node`。
 * 运行期并不依赖 Node，直接双击 OpenShapeBridge.exe 或运行 `node scripts/start.mjs` 等价。
 */
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const BIN = path.join(ROOT, 'go-backend', 'dist', 'OpenShapeBridge.exe');

if (!fs.existsSync(BIN)) {
  console.error('未找到 Go 版可执行文件，请先构建：npm run build:go');
  process.exit(1);
}

const child = spawn(BIN, process.argv.slice(2), { cwd: ROOT, stdio: 'inherit', env: process.env });
child.on('exit', (code, signal) => {
  if (signal) process.exit(0);
  process.exit(code ?? 0);
});
for (const sig of ['SIGINT', 'SIGTERM']) {
  process.on(sig, () => {
    try { child.kill(sig); } catch { /* 子进程可能已退出 */ }
  });
}

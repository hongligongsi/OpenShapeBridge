/**
 * 测试用的“桥接引擎”：忽略输入内容，把预先准备好的参考 STEP 复制到输出路径。
 * 仅用于验证 CX_BRIDGE_CMD 的占位符替换、进程调用与结果校验链路。
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const output = process.argv[3];
if (!output) {
  console.error('missing output path');
  process.exit(2);
}
const fixture = path.join(path.dirname(fileURLToPath(import.meta.url)), 'reference_block.stp');
fs.copyFileSync(fixture, output);

import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import crypto from 'node:crypto';
import { spawn } from 'node:child_process';
import { ConversionError } from './errors.mjs';
import { FAILED_BRIDGE_HINT } from './bridge-hints.mjs';

/** 轻量命令行分词：支持单/双引号包裹含空格的路径，不经过 shell。 */
export function tokenizeCommand(template) {
  const tokens = [];
  let current = '';
  let quote = null;
  let hasContent = false;
  for (let i = 0; i < template.length; i++) {
    const ch = template[i];
    if (quote) {
      if (ch === quote) quote = null;
      else current += ch;
    } else if (ch === '"' || ch === "'") {
      quote = ch;
      hasContent = true;
    } else if (/\s/.test(ch)) {
      if (hasContent) { tokens.push(current); current = ''; hasContent = false; }
    } else {
      current += ch;
      hasContent = true;
    }
  }
  if (quote) throw new ConversionError('E_BRIDGE_CONFIG', '桥接命令模板中的引号未闭合。');
  if (hasContent) tokens.push(current);
  return tokens;
}

function findOnPath(executableNames) {
  const dirs = (process.env.PATH || '').split(path.delimiter).filter(Boolean);
  for (const dir of dirs) {
    for (const name of executableNames) {
      const candidate = path.join(dir, name);
      try {
        if (fs.statSync(candidate).isFile()) return candidate;
      } catch { /* 继续查找 */ }
    }
  }
  return null;
}

/**
 * 解析当前可用的原生 CAD 桥接引擎。
 * 只支持用户明确配置或已在 PATH 中的商用/自备转换器，不捆绑、不绕过任何许可。
 * 环境变量：
 *   CX_BRIDGE_CMD           自定义桥接命令模板，必须含 {input} 与 {output}，可选 {format}
 *   CX_CROSSMANAGER_CMD     DATKIT CrossManager Advanced 的 CLI 可执行文件
 *   CX_CROSSMANAGER_CONFIG  dtkConfig.dtk 路径（默认取 CLI 同目录）
 *   CX_CROSSMANAGER_SCHEMA  schema 目录（默认取 CLI 同目录下 schema）
 */
export function resolveBridge(env = process.env) {
  const custom = (env.CX_BRIDGE_CMD || '').trim();
  if (custom) {
    try {
      const tokens = tokenizeCommand(custom);
      const valid = tokens.length >= 2 && tokens.some((t) => t.includes('{input}')) && tokens.some((t) => t.includes('{output}'));
      if (!valid) {
        return {
          configured: false,
          kind: 'custom',
          label: '自定义桥接命令',
          detail: 'CX_BRIDGE_CMD 必须包含可执行程序，并同时包含 {input} 与 {output} 占位符。',
          hint: '示例：CX_BRIDGE_CMD="C:\\Tools\\cadconv.exe" --in {input} --out {output} --format {format}',
        };
      }
      return {
        configured: true,
        kind: 'custom',
        label: '自定义桥接命令',
        detail: '通过 CX_BRIDGE_CMD 接入的本机命令行转换器。',
        hint: '',
      };
    } catch (error) {
      return { configured: false, kind: 'custom', label: '自定义桥接命令', detail: error.message, hint: '请检查 CX_BRIDGE_CMD 的引号与占位符。' };
    }
  }

  let cmd = (env.CX_CROSSMANAGER_CMD || '').trim();
  if (!cmd) {
    cmd = findOnPath(['dtk_CrossManagerCmd_x64.exe', 'dtk_CrossManagerCmd.exe', 'dtk_CrossManagerCmd']) || '';
  }
  if (cmd) {
    const dir = path.dirname(cmd);
    const config = env.CX_CROSSMANAGER_CONFIG || path.join(dir, 'dtkConfig.dtk');
    const schema = env.CX_CROSSMANAGER_SCHEMA || path.join(dir, 'schema');
    const missing = [];
    if (!fs.existsSync(cmd)) missing.push('CLI 可执行文件');
    if (!fs.existsSync(config)) missing.push('dtkConfig.dtk');
    if (!fs.existsSync(schema)) missing.push('schema 目录');
    if (missing.length) {
      return {
        configured: false,
        kind: 'crossmanager',
        label: 'DATKIT CrossManager CLI',
        detail: `已发现 CrossManager 配置，但缺少：${missing.join('、')}（${dir}）。`,
        hint: '请把 CX_CROSSMANAGER_CMD、CX_CROSSMANAGER_CONFIG、CX_CROSSMANAGER_SCHEMA 指向 Advanced 版安装目录中的真实文件。',
      };
    }
    return {
      configured: true,
      kind: 'crossmanager',
      label: 'DATKIT CrossManager CLI',
      detail: `已接入 Advanced CLI：${path.basename(cmd)}。原生 CAD 文件只在本机由 CrossManager 处理。`,
      hint: '',
    };
  }

  return {
    configured: false,
    kind: null,
    label: '未接入桥接引擎',
    detail: '本机未检测到 DATKIT CrossManager Advanced CLI 或自定义桥接命令。',
    hint: 'SLDPRT / SLDASM / PRT / X_T / JT / SAT 需要商用桥接引擎；请查看《桥接引擎接入指南》。',
  };
}

function isAsciiPath(p) {
  // eslint-disable-next-line no-control-regex
  return /^[\x20-\x7e]+$/.test(p);
}

function runProcess(executable, args, options) {
  return new Promise((resolve, reject) => {
    let stdout = '';
    let stderr = '';
    let child;
    try {
      child = spawn(executable, args, {
        cwd: options.cwd,
        env: process.env,
        shell: false,
        windowsHide: true,
        stdio: ['ignore', 'pipe', 'pipe'],
      });
    } catch (error) {
      reject(error);
      return;
    }
    const cap = (current, chunk) => (current + chunk.toString('utf8')).slice(-8192);
    child.stdout.on('data', (chunk) => { stdout = cap(stdout, chunk); });
    child.stderr.on('data', (chunk) => { stderr = cap(stderr, chunk); });
    child.on('error', reject);
    child.on('close', (code, signal) => resolve({ code, signal, stdout, stderr }));
  });
}

/** 清理日志或错误摘要中的敏感换行与过长内容。 */
function summarize(text) {
  return String(text || '').replace(/\s+/g, ' ').trim().slice(-260);
}

/**
 * 调用桥接引擎把原生 CAD 文件转换为 STEP，并写入 tempOutputPath。
 * 作业超时由上层 JobManager 杀掉整个 worker 保证；这里只负责启动与校验退出码。
 */
export async function runBridgeConversion(options) {
  const { inputPath, tempOutputPath, format, ext } = options;
  const bridge = resolveBridge(process.env);
  if (!bridge.configured) {
    throw new ConversionError(
      'E_BRIDGE_REQUIRED',
      `「${format.label}」是原生 CAD 格式，需要桥接引擎才能转换为 STEP；当前${bridge.label}。`,
      { hint: bridge.hint || FAILED_BRIDGE_HINT },
    );
  }

  // 按 CrossManager 的已知限制，把中间文件放到短小的纯英文临时目录，
  // 避免源目录中的中文、空格或特殊字符导致桥接失败。
  const baseTmp = process.env.CX_BRIDGE_TMP || os.tmpdir();
  const workDir = path.join(baseTmp, `cx_bridge_${process.pid}_${crypto.randomBytes(4).toString('hex')}`);
  const inFile = path.join(workDir, `input.${ext}`);
  const outFile = path.join(workDir, 'output.stp');
  fs.mkdirSync(workDir, { recursive: true });
  fs.copyFileSync(inputPath, inFile);

  try {
    if (bridge.kind === 'custom') {
      const tokens = tokenizeCommand((process.env.CX_BRIDGE_CMD || '').trim());
      const bridgeInput = ext === 'prt'
        ? (process.env.CX_BRIDGE_PRT_FORMAT || 'CREO')
        : format.bridgeInput;
      const variables = {
        input: inFile, output: outFile, format: bridgeInput, ext, sourceFormat: format.label, dir: workDir,
      };
      const substituted = tokens.map((token) => token.replace(/\{(input|output|format|ext|sourceFormat|dir)\}/g, (_, k) => variables[k]));
      const [exe, ...args] = substituted;
      const result = await runProcess(exe, args, { cwd: workDir });
      if (result.code !== 0) {
        throw new ConversionError('E_BRIDGE_FAILED', `桥接命令执行失败（退出码 ${result.code ?? result.signal ?? '未知'}）。`, {
          hint: summarize(result.stderr || result.stdout) || FAILED_BRIDGE_HINT,
        });
      }
    } else {
      const cmd = (process.env.CX_CROSSMANAGER_CMD || '').trim() || findOnPath(['dtk_CrossManagerCmd_x64.exe', 'dtk_CrossManagerCmd.exe', 'dtk_CrossManagerCmd']);
      const dir = path.dirname(cmd);
      const config = process.env.CX_CROSSMANAGER_CONFIG || path.join(dir, 'dtkConfig.dtk');
      const schema = process.env.CX_CROSSMANAGER_SCHEMA || path.join(dir, 'schema');
      const inputFormat = ext === 'prt' ? (process.env.CX_BRIDGE_PRT_FORMAT || 'CREO') : format.bridgeInput;
      // 文档记载的参数顺序：[输入文件] [输出文件] [配置文件] [schema 目录] [输入格式] [输出格式]
      const args = [inFile, outFile, config, schema, inputFormat, 'STEP'];
      const result = await runProcess(cmd, args, { cwd: workDir });
      if (result.code !== 0) {
        throw new ConversionError('E_BRIDGE_FAILED', `CrossManager 执行失败（退出码 ${result.code ?? result.signal ?? '未知'}）。`, {
          hint: summarize(result.stderr || result.stdout) || FAILED_BRIDGE_HINT,
        });
      }
    }

    if (!fs.existsSync(outFile) || fs.statSync(outFile).size < 200) {
      throw new ConversionError('E_BRIDGE_FAILED', '桥接引擎已结束，但没有生成有效的 STEP 文件。', {
        hint: `${FAILED_BRIDGE_HINT} 另请确认当前 CrossManager 为 Advanced 版（CLI 为其功能），且输入格式名称与已安装版本一致。`,
      });
    }
    fs.copyFileSync(outFile, tempOutputPath);
    return { engine: bridge.label, asciiWorkdir: isAsciiPath(workDir) };
  } finally {
    try { fs.rmSync(workDir, { recursive: true, force: true }); } catch { /* 清理失败不影响主流程 */ }
  }
}

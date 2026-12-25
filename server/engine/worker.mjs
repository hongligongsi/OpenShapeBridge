/**
 * 转换 worker：每个任务独占一个子进程。
 * 好处：
 *  1) 重型 WASM / 大文件解析不会阻塞本地 HTTP 服务；
 *  2) 任一任务崩溃、超时或被终止，都不会影响队列中的其他文件；
 *  3) 任务结束即释放内存，不把模型留在常驻进程里。
 */
import fs from 'node:fs';
import { parseStlBuffer } from './stl.mjs';
import { writeFacetedStep } from './step-writer.mjs';
import { verifyStepFile } from './step-verify.mjs';
import { convertIgesToStep } from './iges.mjs';
import { runBridgeConversion } from './bridge.mjs';
import { ConversionError, toPublicError } from './errors.mjs';
import { FORMATS } from '../formats.mjs';
import { MAX_STL_TRIANGLES } from '../config.mjs';
import { resolveBridge } from './bridge.mjs';

const formatByKey = new Map(FORMATS.map((format) => [format.key, format]));

/** 发送进度事件；父进程在超时/中断后可能已断开，忽略发送失败。 */
function send(message) {
  return new Promise((resolve) => {
    if (!process.send) return resolve();
    try {
      process.send(message, () => resolve());
    } catch {
      resolve();
    }
  });
}

/**
 * 只有能真实度量的阶段（如 STL 按三角面数推进）才上报百分比；
 * 其余阶段传 null，由界面显示“处理中”而不伪造进度数字。
 */
function progress(percent, phase, stage) {
  const value = percent === null || percent === undefined
    ? null
    : Math.max(0, Math.min(100, Math.round(percent)));
  void send({ type: 'progress', progress: value, phase, stage });
}

async function runJob(job) {
  const format = formatByKey.get(job.formatKey);
  if (!format) throw new ConversionError('E_UNSUPPORTED_FORMAT', `不支持的输入格式：${job.ext || '未知'}`);

  const common = {
    inputPath: job.inputPath,
    tempOutputPath: job.tempOutputPath,
    productName: job.name,
  };

  if (job.formatKey === 'STL') {
    progress(6, 'reading', '正在读取 STL 网格');
    const buffer = fs.readFileSync(job.inputPath);
    const parsed = parseStlBuffer(buffer, { maxTriangles: MAX_STL_TRIANGLES });
    progress(24, 'reading', `已读取 ${parsed.triangleCount.toLocaleString('en-US')} 个三角面`);
    const written = writeFacetedStep(parsed.triangles, {
      outputPath: job.tempOutputPath,
      productName: job.name,
      unitScale: job.unitScale,
      onProgress: (p) => progress(p, 'writing', '正在生成 STEP 实体'),
    });
    progress(96, 'verifying', '正在校验 STEP 完整性');
    const verified = verifyStepFile(job.tempOutputPath);
    const warnings = [];
    if (written.mesh.dropped > 0) {
      warnings.push(`已忽略 ${written.mesh.dropped} 个退化三角面（顶点重合或面积为零）。`);
    }
    if (!verified.closed) {
      warnings.push(
        `STL 存在 ${written.mesh.openEdges} 条开放边 / ${written.mesh.nonManifoldEdges} 条非流形边，无法构成封闭实体；已如实输出为曲面壳体 STEP。`,
      );
    }
    if (written.mesh.dropped > 0 && parsed.triangleCount > 0 && written.mesh.dropped / parsed.triangleCount > 0.02) {
      warnings.push('退化面比例超过 2%，建议检查源模型质量。');
    }
    return {
      engine: 'OpenShapeBridge Mesh→B-Rep',
      engineDetail: '内置流式 STEP AP214 写出器（已验证可被 OpenCascade 回读为实体）',
      sourceFormat: 'STL',
      sourceUnit: job.sourceUnit || 'mm',
      outputUnit: 'mm',
      unitScale: written.unitScale,
      representation: verified.representation,
      closed: verified.closed,
      faces: verified.faces,
      sourceStats: {
        kind: parsed.kind,
        triangles: parsed.triangleCount,
        vertices: written.mesh.vertices,
        edges: written.mesh.edges,
        degenerateDropped: written.mesh.dropped,
        openEdges: written.mesh.openEdges,
        nonManifoldEdges: written.mesh.nonManifoldEdges,
      },
      outputStats: {
        faces: verified.faces,
        closed: verified.closed,
        representation: verified.representation,
      },
      bytes: verified.bytes,
      sha256: written.sha256,
      warnings,
    };
  }

  if (job.formatKey === 'IGES') {
    const result = await convertIgesToStep(job.inputPath, job.tempOutputPath, {
      onProgress: (p, phase, stage) => progress(p, phase, stage),
    });
    const warnings = [];
    if (!result.closed) warnings.push('IGES 为曲面/壳体结构，已按原样转写为 STEP 曲面模型，未强行缝合为封闭实体。');
    return {
      engine: result.engine,
      engineDetail: '内置 OpenCascade IGES 读取器与 STEP AP214 写出器',
      sourceFormat: 'IGES',
      representation: result.representation,
      closed: result.closed,
      faces: result.faces,
      sourceStats: { kind: 'iges' },
      outputStats: { faces: result.faces, closed: result.closed, representation: result.representation },
      bytes: result.bytes,
      sha256: result.sha256,
      warnings,
    };
  }

  if (!format.builtin) {
    progress(null, 'reading', `正在调用桥接引擎处理 ${format.label}`);
    const bridge = resolveBridge(process.env);
    await runBridgeConversion({
      inputPath: job.inputPath,
      tempOutputPath: job.tempOutputPath,
      format,
      ext: job.ext,
      name: job.name,
    });
    progress(null, 'verifying', '正在校验桥接输出');
    const verified = verifyStepFile(job.tempOutputPath, { code: 'E_BRIDGE_FAILED' });
    return {
      engine: bridge.label || '桥接引擎',
      engineDetail: '由本机已授权桥接引擎转换，文件未离开本机',
      sourceFormat: format.label,
      representation: verified.representation,
      closed: verified.closed,
      faces: verified.faces,
      sourceStats: { kind: 'native-cad' },
      outputStats: { faces: verified.faces, closed: verified.closed, representation: verified.representation },
      bytes: verified.bytes,
      sha256: (await import('./step-verify.mjs')).sha256File(job.tempOutputPath),
      warnings: verified.closed ? [] : ['桥接输出为曲面/装配壳体，并非单一封闭实体。'],
    };
  }

  throw new ConversionError('E_UNSUPPORTED_FORMAT', `当前版本没有可用的 ${format.label} 转换引擎。`);
}

process.on('message', async (message) => {
  if (!message || message.type !== 'run') return;
  let payload;
  try {
    const data = await runJob(message.job);
    payload = { type: 'result', ok: true, data };
  } catch (error) {
    if (process.env.CX_DEBUG) console.error('[worker]', error);
    payload = { type: 'result', ok: false, error: toPublicError(error) };
  }
  await send(payload);
  process.exit(0);
});

// 父进程异常退出时不留下孤儿 worker。
process.on('disconnect', () => process.exit(0));

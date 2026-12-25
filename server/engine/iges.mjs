import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';
import { ConversionError } from './errors.mjs';
import { verifyStepFile, sha256File } from './step-verify.mjs';

const require = createRequire(import.meta.url);
const ENGINE_DIR = path.dirname(fileURLToPath(import.meta.url));
const VENDOR_DIR = path.join(ENGINE_DIR, 'vendor');

let occPromise = null;

/**
 * 延迟加载 OpenCascade WASM。只有 IGES 任务才会触发加载，
 * 所以纯 STL 批量转换不必承担 63 MB WASM 的初始化成本。
 */
export function loadOpenCascade() {
  if (!occPromise) {
    occPromise = (async () => {
      const factory = require(path.join(VENDOR_DIR, 'opencascade.cjs'));
      const wasmBinary = fs.readFileSync(path.join(VENDOR_DIR, 'opencascade.wasm.wasm'));
      return factory({ wasmBinary });
    })();
  }
  return occPromise;
}

/**
 * IGES / IGS → STEP AP214。
 *
 * 说明：IGES 本身以曲面、修剪面和壳体为主，并不保证是封闭实体。
 * 这里使用 OpenCascade 的 IGESControl_Reader 读入并原样转写为 STEP，
 * 不强行缝合为实体，以免在复杂曲面上引入新的拓扑错误。
 * 输出是封闭实体还是曲面壳体，会由 verifyStepFile 如实识别并回传给前端。
 *
 * @param {string} inputPath 源 IGES 路径
 * @param {string} tempOutputPath 临时输出路径（.stp）
 * @param {{ onProgress?: (progress: number | null, phase: string, stage: string) => void }} [options]
 */
export async function convertIgesToStep(inputPath, tempOutputPath, options = {}) {
  const onProgress = options.onProgress || (() => {});
  // IGES / 桥接内核不提供可度量的完成比例，只上报阶段状态，不伪造百分比。
  onProgress(null, 'reading', '正在加载本机 CAD 内核');
  const oc = await loadOpenCascade();
  onProgress(null, 'reading', '正在读取 IGES 曲面');

  // opencascade.js 7.4 的 WASM 构建对较长文件名存在兼容问题（>10 字符会返回读取失败），
  // 因此固定使用 8.3 风格的短路径；worker 一次只处理一个任务，不会互相覆盖。
  const inVfs = '/cxin.igs';
  const outVfs = '/cxout.stp';
  let inputWritten = false;
  let outputWritten = false;

  try {
    // OpenCascade WASM 只能访问 Emscripten 虚拟文件系统，先把源文件写入内存 FS。
    const inputBuffer = fs.readFileSync(inputPath);
    oc.FS.writeFile(inVfs, inputBuffer);
    inputWritten = true;

    const reader = new oc.IGESControl_Reader_1();
    const readStatus = reader.ReadFile(inVfs);
    // IFSelect_RetDone === 1；其他值意味着文件损坏、不是 IGES 或版本不受支持。
    if (!readStatus || readStatus.value !== 1) {
      throw new ConversionError('E_IGES_READ', '无法读取该 IGES 文件，文件可能已损坏或不是有效的 IGES。', {
        hint: '请用原建模软件重新导出 IGES（推荐 IGES 5.3），再重试转换。',
      });
    }
    onProgress(null, 'reading', '正在展开 IGES 修剪曲面');
    reader.TransferRoots();
    const shape = reader.OneShape();
    if (!shape || shape.IsNull()) {
      throw new ConversionError('E_IGES_TRANSFER', 'IGES 文件里没有可转换的几何体。', {
        hint: '请确认文件中包含三维曲面或实体，而不是空白图纸或仅注释数据。',
      });
    }

    onProgress(null, 'writing', '正在写出 STEP AP214');
    // 注意：文件名必须保存在变量中、在独立语句里传入 Write；
    // 这是规避 opencascade.js 7.4 在个别调用序列下字符串参数被提前回收的问题。
    let writer = new oc.STEPControl_Writer_1();
    writer.Transfer(shape, 0, true);
    const firstOut = outVfs;
    writer.Write(firstOut);
    let actualOut = firstOut;
    if (!oc.FS.analyzePath(actualOut).exists) {
      // 某些 WASM 运行状态会让第一次写出静默失败，换一个全新的 writer 再试一次。
      writer = new oc.STEPControl_Writer_1();
      writer.Transfer(shape, 0, true);
      actualOut = '/cxout2.stp';
      writer.Write(actualOut);
    }
    if (!oc.FS.analyzePath(actualOut).exists) {
      throw new ConversionError('E_STEP_WRITE', 'STEP 写出失败，未能生成输出文件。', {
        hint: '请重试；若仍失败，可先在原软件中将 IGES 导出为 STEP 再使用。',
      });
    }
    outputWritten = true;
    const outputBytes = Buffer.from(oc.FS.readFile(actualOut));
    fs.writeFileSync(tempOutputPath, outputBytes);

    onProgress(null, 'verifying', '正在校验 STEP 完整性');
    let verified;
    try {
      verified = verifyStepFile(tempOutputPath, { code: 'E_STEP_WRITE' });
    } catch (error) {
      // IGES 源可能只包含线框/点等零维或一维实体，OpenCascade 仍会写出 STEP 外壳，
      // 但其中没有任何 ADVANCED_FACE。这类结果不可用，必须明确拒绝。
      if (!outputBytes.includes('ADVANCED_FACE')) {
        throw new ConversionError('E_IGES_EMPTY_GEOMETRY', 'IGES 文件中未发现可用的三维曲面或实体（可能仅含曲线、点或二维图形）。', {
          hint: '请在建模软件中确认导出的是三维曲面/实体，再重试。',
        });
      }
      throw error;
    }
    return {
      engine: 'OpenCascade 7.4 (WASM)',
      faces: verified.faces,
      closed: verified.closed,
      representation: verified.representation,
      bytes: verified.bytes,
      sha256: sha256File(tempOutputPath),
      sourceFormat: 'IGES',
    };
  } finally {
    // 清理虚拟文件系统，避免同一 worker 处理多个任务时占用内存。
    try { if (inputWritten) oc.FS.unlink(inVfs); } catch { /* ignore */ }
    if (outputWritten) {
      for (const name of [outVfs, '/cxout2.stp']) {
        try { if (oc.FS.analyzePath(name).exists) oc.FS.unlink(name); } catch { /* ignore */ }
      }
    }
  }
}

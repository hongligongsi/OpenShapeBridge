/**
 * 运行时配置。所有上限都在服务端强制执行，前端的校验只是为了尽早给出反馈。
 * 单位：字节（size）与毫秒（timeout）。
 */
const num = (value, fallback) => {
  const n = Number(value);
  return Number.isFinite(n) && n > 0 ? n : fallback;
};

export const APP_NAME = 'OpenShapeBridge';
export const APP_VERSION = '1.0.0';

/** 需求硬约束：任意输入文件不超过 200 MB（含查看器上传与模型格式转换上传）。 */
export const MAX_FILE_MB = 200;
export const MAX_FILE_BYTES = MAX_FILE_MB * 1024 * 1024;

/** 超过该体积即提示“文件较大，转换耗时更长”。 */
export const LARGE_FILE_MB = 20;
export const LARGE_FILE_BYTES = LARGE_FILE_MB * 1024 * 1024;

/** 超密 STL 的稳定上限：30 万三角面约生成 500 MB STEP，继续放大会拖垮本机内存。 */
export const MAX_STL_TRIANGLES = num(process.env.CX_MAX_STL_TRIANGLES, 300_000);
/** 单次最多同时添加 24 个文件，避免浏览器与队列过载。 */
export const MAX_BATCH_FILES = 24;

/** 本地数据保留时间：到期后自动删除输入、输出与临时文件，仅保留不含内容的记录。 */
export const RETENTION_HOURS = num(process.env.CX_RETENTION_HOURS, 24);
export const RETENTION_MS = RETENTION_HOURS * 60 * 60 * 1000;

export const CONVERT_TIMEOUT_MS = num(process.env.CX_CONVERT_TIMEOUT_MS, 180_000);
export const BRIDGE_TIMEOUT_MS = num(process.env.CX_BRIDGE_TIMEOUT_MS, 300_000);

export const MAX_HISTORY = 200;

/** 仅监听回环地址：不做局域网共享，也不暴露到公网。 */
export const HOST = '127.0.0.1';
export const DEFAULT_PORT = num(process.env.PORT, 5178);

/** 本地数据目录：默认位于项目内 .openshapebridge/，不写入用户文档目录。 */
import { fileURLToPath } from 'node:url';

export const DATA_DIR = process.env.CX_DATA_DIR
  ? process.env.CX_DATA_DIR
  : fileURLToPath(new URL('../.openshapebridge/', import.meta.url));

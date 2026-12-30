import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  APP_NAME,
  APP_VERSION,
  MAX_FILE_MB,
  LARGE_FILE_MB,
  MAX_STL_TRIANGLES,
  MAX_BATCH_FILES,
  RETENTION_HOURS,
  HOST,
} from './config.mjs';

const ROOT_DIR = fileURLToPath(new URL('..', import.meta.url));
const CERT_FILE = path.join(ROOT_DIR, 'compliance', 'certificate.json');

/**
 * 读取认证登记信息。ISO/IEC 证书只能由第三方认证机构签发，
 * 因此这里绝不“自动生成”证书：没有真实编号与机构信息时一律按未认证展示。
 */
export function readCertificate() {
  const fallback = {
    standard: 'ISO/IEC 27001 & ISO/IEC 27701',
    status: 'not_certified',
    statusLabel: '待认证机构签发',
    certificateNumber: null,
    certificationBody: null,
    validUntil: null,
    scope: null,
    certificateFile: null,
    statement:
      '本软件按 ISO/IEC 27001 与 ISO/IEC 27701 的控制域进行设计与自评；认证须由认可的第三方认证机构对运营组织审核后签发。当前版本尚未取得证书。',
  };
  let raw;
  try {
    raw = JSON.parse(fs.readFileSync(CERT_FILE, 'utf8'));
  } catch {
    return fallback;
  }
  const required = ['certificateNumber', 'certificationBody', 'validUntil', 'scope'];
  const claimsCertified = raw.status === 'certified' && required.every((key) => typeof raw[key] === 'string' && raw[key].trim().length > 0);
  if (!claimsCertified) {
    return {
      ...fallback,
      ...raw,
      status: raw.status === 'in_progress' ? 'in_progress' : 'not_certified',
      statusLabel: raw.statusLabel || fallback.statusLabel,
    };
  }
  return { ...fallback, ...raw, status: 'certified', statusLabel: raw.statusLabel || '已认证' };
}

/**
 * 技术控制域自评清单（不是认证结论，仅用于说明软件已落实的安全设计，
 * 以及认证审核时仍需组织层面提供的管理体系证据）。
 */
export function buildControlMapping() {
  return [
    {
      id: 'A.5 / 数据最小化',
      title: '只保留完成任务所需的最少数据',
      detail: '转换成功后立即删除输入副本；输出与未完成任务的输入最多保留 24 小时，之后自动清除。',
      implemented: true,
    },
    {
      id: 'A.8 / 资产管理',
      title: '模型内容不进入日志与遥测',
      detail: '任务工作记录只保存文件名、大小、哈希与状态等元数据；不记录几何内容，也不上报任何使用数据。',
      implemented: true,
    },
    {
      id: 'A.8 / 访问控制',
      title: '仅本机回环可访问',
      detail: '服务只绑定 127.0.0.1，并校验 Host 请求头，阻断 DNS 重绑定与局域网访问；不启用 CORS。',
      implemented: true,
    },
    {
      id: 'A.8 / 传输保护',
      title: '数据不经过网络传输',
      detail: '浏览器与本机服务之间的通信不离开设备；页面不加载任何外部脚本、字体、统计或 CDN 资源。',
      implemented: true,
    },
    {
      id: 'A.8 / 恶意软件防护',
      title: '每个任务独立进程与超时终止',
      detail: '解析在受限的子进程中执行，单任务超时会被强制终止，不会波及其他文件或主服务。',
      implemented: true,
    },
    {
      id: 'A.5 / 隐私权利响应',
      title: '一键彻底清除本机数据',
      detail: '“隐私与安全”页提供立即清除入口，删除全部输入、输出、临时文件与任务工作记录，无需等待保留期。',
      implemented: true,
    },
    {
      id: 'PIMS / 组织治理',
      title: '认证审核所需的管理体系材料',
      detail: '适用范围声明、风险评估、内部审核、管理评审与纠正措施等属于运营组织的管理责任，需在认证审核前另行准备（软件本身不构成认证）。',
      implemented: false,
    },
  ];
}

/**
 * 生成“隐私与安全”页使用的运行时姿态快照。
 * @param {{ manager: import('./job-manager.mjs').JobManager, port: number }} options
 */
export function buildPosture({ manager, port }) {
  const certificate = readCertificate();
  const checks = [
    {
      id: 'loopback',
      title: '仅回环地址监听',
      detail: `服务绑定在 ${HOST}:${port}，局域网与其他设备无法访问。`,
      ok: true,
    },
    {
      id: 'host-guard',
      title: 'Host 请求头校验',
      detail: '只接受 localhost / 127.0.0.1 的请求，阻断 DNS 重绑定攻击。',
      ok: true,
    },
    {
      id: 'csp',
      title: '严格内容安全策略',
      detail: "connect-src 'self'，页面无法向任何外部域发起请求；无内联脚本、无外部资源。",
      ok: true,
    },
    {
      id: 'no-telemetry',
      title: '零遥测、零统计、零外链',
      detail: '内置转换引擎不发起任何出站网络请求；不集成分析 SDK、错误上报或广告组件。',
      ok: true,
    },
    {
      id: 'retention',
      title: `自动保留策略：${RETENTION_HOURS} 小时`,
      detail: '到期自动删除输入副本与输出文件；记录仅保留不含模型内容的元数据。',
      ok: true,
    },
    {
      id: 'wipe',
      title: '一键清除本机数据',
      detail: '无需等待保留期，可立即删除全部上传、输出、临时文件与任务工作记录。',
      ok: true,
    },
  ];

  return {
    generatedAt: new Date().toISOString(),
    app: { name: APP_NAME, version: APP_VERSION },
    runtime: {
      bindAddress: HOST,
      port,
      hostGuard: true,
      csp: true,
      telemetry: false,
      externalAssets: false,
      builtinEngineNetworkAccess: false,
      note: '内置引擎全程离线；若接入第三方桥接命令，其行为由接入方负责，请仅连接可信的本机转换器。',
    },
    policy: {
      maxFileMB: MAX_FILE_MB,
      largeFileMB: LARGE_FILE_MB,
      retentionHours: RETENTION_HOURS,
      maxStlTriangles: MAX_STL_TRIANGLES,
      maxBatchFiles: MAX_BATCH_FILES,
      deleteInputOnSuccess: true,
    },
    checks,
    certificate,
    controls: buildControlMapping(),
    data: manager.getLocalDataSummary(),
  };
}

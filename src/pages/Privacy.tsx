import { useState } from 'react';
import {
  Award,
  CheckCircle2,
  CircleDashed,
  Clock3,
  Database,
  FileText,
  HardDrive,
  Info,
  LockKeyhole,
  RefreshCw,
  Server,
  ShieldCheck,
  Trash2,
} from 'lucide-react';
import { useApp } from '../state/AppContext';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { formatBytes, formatFullDateTime } from '../lib/format';
import { privacyCopy } from '../lib/deploy';

/**
 * 隐私与安全页：如实展示本机处理架构、控制项、认证状态与数据保留策略。
 *
 * 这个页面的设计原则是「只显示服务端此刻的真实状态，不写宣传文案」：
 *   - 监听地址、Host 校验、CSP、遥测等全部来自 GET /api/security/posture 的实时返回，不是硬编码。
 *   - 认证状态只认 compliance/certificate.json；未认证就显示「待认证机构签发」，不展示虚构编号。
 *   - 本地数据占用是实际扫描目录得到的数字，用户能看见「确实有 / 确实没有」文件留在本机。
 *   - 「彻底清除」是不可逆操作，必须经 ConfirmDialog 二次确认。
 *
 * 它是 SECURITY.md 里每一条承诺的可视化对照——改安全机制时记得同步这里的文案与 SECURITY.md。
 */
export function Privacy() {
  const { posture, postureLoading, refreshPosture, clearAll, notify, caps } = useApp();
  /** 确认框开关；清除动作只在用户明确点「确认」后才执行。 */
  const [confirmOpen, setConfirmOpen] = useState(false);
  /** 正在清除 / 正在刷新：禁用对应按钮，防止重复点击。 */
  const [clearing, setClearing] = useState(false);
  const [refreshing, setRefreshing] = useState(false);

  const handleRefresh = async () => {
    setRefreshing(true);
    await refreshPosture();
    setRefreshing(false);
  };

  /**
   * 执行彻底清除。clearAll（AppContext）会调 POST /api/maintenance/clear，成功后服务端广播 reset 事件，
   * 模型格式转换与任务工作记录页的列表随之清空。失败时保留确认框让用户知道没成功。
   */
  const handleClear = async () => {
    setClearing(true);
    const ok = await clearAll();
    setClearing(false);
    setConfirmOpen(false);
    if (!ok) notify('error', '清除未完成', '请确认本机服务仍在运行后重试。');
  };

  // 姿态数据未到时显示加载态；加载过但失败则显示「暂时无法读取」而不是空白卡片。
  if (!posture) {
    return (
      <div className="page privacy">
        <header className="page-head">
          <div>
            <div className="eyebrow">隐私与安全</div>
            <h1 className="page-title">正在读取本机安全姿态…</h1>
          </div>
        </header>
        <div className="panel privacy-loading">
          {postureLoading ? <span className="spinner" /> : <Info size={18} />}
          <span>{postureLoading ? '正在读取本机安全姿态…' : '暂时无法读取安全姿态，请稍后重试。'}</span>
        </div>
      </div>
    );
  }

  const { runtime, policy, checks, certificate, controls, data } = posture;
  const certTone = certificate.status === 'certified' ? 'is-ok' : certificate.status === 'in_progress' ? 'is-progress' : 'is-warn';
  const totalBytes = data.uploads.bytes + data.outputs.bytes + data.temp.bytes;
  const totalFiles = data.uploads.files + data.outputs.files + data.temp.files;
  const implemented = controls.filter((item) => item.implemented).length;

  const certRows: { label: string; value: string }[] = [
    { label: '认证标准', value: certificate.standard },
    { label: '证书编号', value: certificate.certificateNumber || '尚未签发' },
    { label: '认证机构', value: certificate.certificationBody || '尚未指派' },
    { label: '有效期至', value: certificate.validUntil || '—' },
    { label: '认证范围', value: certificate.scope || '—' },
  ];

  return (
    <div className="page privacy">
      <header className="page-head">
        <div>
          <div className="eyebrow">隐私与安全</div>
          <h1 className="page-title">模型不离开这台电脑，是唯一的设计前提。</h1>
          <p className="page-lede">
            OpenShapeBridge 不设云端服务，也没有遥测。下面的每一项状态都来自本机服务此刻的真实配置，而不是宣传文案。
          </p>
        </div>
        <button type="button" className="button button--ghost" onClick={() => void handleRefresh()} disabled={refreshing}>
          {refreshing ? <span className="spinner spinner--sm" /> : <RefreshCw size={15} />} 重新检测
        </button>
      </header>

      <div className="privacy-top">
        <section className="panel statement-card" aria-label="处理声明">
          <div className="statement-card__head">
            <span className="statement-card__icon"><LockKeyhole size={24} strokeWidth={1.9} /></span>
            <div>
              {/* 随部署模式切换：本地模式是「零上传」承诺；服务器模式如实说明文件仅在部署者的服务器上处理。 */}
              <h2>{privacyCopy(caps?.deployMode).statementTitle}</h2>
              <p>
                {caps?.deployMode === 'server' ? (
                  <>文件从浏览器上传到你部署的这台服务器，解析、转换与下载全部在服务器内完成，按保留期自动清理。</>
                ) : (
                  <>文件从浏览器直连 <code>127.0.0.1</code> 上的本机服务，解析、转换与下载全部在这台设备内完成。</>
                )}
                {' '}应用不包含任何统计 SDK、远程字体或第三方脚本，也
                {caps?.deployMode === 'server' ? '不会把模型转发到其他网络' : '无法把模型发送到外部网络'}。
              </p>
            </div>
          </div>
          <dl className="runtime-grid">
            <div>
              <dt><Server size={14} /> 监听地址</dt>
              <dd>{runtime.bindAddress}:{runtime.port}</dd>
            </div>
            <div>
              <dt><ShieldCheck size={14} /> Host 白名单</dt>
              <dd>{runtime.hostGuard ? '已启用（拒绝非回环 Host）' : '未启用'}</dd>
            </div>
            <div>
              <dt><FileText size={14} /> 内容安全策略</dt>
              <dd>{runtime.csp ? "default-src 'self'，禁止外链" : '未启用'}</dd>
            </div>
            <div>
              <dt><CircleDashed size={14} /> 遥测与统计</dt>
              <dd>{runtime.telemetry ? '存在' : '无'}</dd>
            </div>
            <div>
              <dt><CircleDashed size={14} /> 外部资源</dt>
              <dd>{runtime.externalAssets ? '存在' : '无（字体、图标、脚本全部本地打包）'}</dd>
            </div>
            <div>
              <dt><CircleDashed size={14} /> 内置引擎联网</dt>
              <dd>{runtime.builtinEngineNetworkAccess ? '存在' : '无（转换引擎在本机子进程内离线运行）'}</dd>
            </div>
          </dl>
          <p className="fine-print"><Info size={13} /> {runtime.note}</p>
        </section>

        <section className={`panel cert-card ${certTone}`} aria-label="ISO/IEC 认证状态" data-testid="cert-card">
          <header className="cert-card__head">
            <span className="cert-card__medal"><Award size={22} strokeWidth={1.9} /></span>
            <div>
              <h2>ISO/IEC 安全与隐私认证</h2>
              <p className="cert-card__standard">{certificate.standard}</p>
            </div>
          </header>
          <div className={`cert-status ${certTone}`}>
            <span className="cert-status__dot" aria-hidden="true" />
            <span>{certificate.statusLabel}</span>
            <span className="cert-status__code">{certificate.status}</span>
          </div>
          <dl className="cert-rows">
            {certRows.map((row) => (
              <div key={row.label}>
                <dt>{row.label}</dt>
                <dd>{row.value}</dd>
              </div>
            ))}
          </dl>
          <p className="cert-statement">{certificate.statement}</p>
        </section>
      </div>

      <div className="privacy-columns">
        <section className="panel" aria-label="安全自检">
          <header className="panel__head">
            <div>
              <h2 className="panel__title"><ShieldCheck size={17} /> 安全自检</h2>
              <p className="panel__sub">生成于 {formatFullDateTime(Date.parse(posture.generatedAt))} · 共 {checks.length} 项，{checks.filter((c) => c.ok).length} 项通过</p>
            </div>
          </header>
          <ul className="check-list">
            {checks.map((check) => (
              <li key={check.id} className={`check-row ${check.ok ? 'is-ok' : 'is-bad'}`}>
                <span className="check-row__icon">
                  {check.ok ? <CheckCircle2 size={17} /> : <CircleDashed size={17} />}
                </span>
                <div>
                  <strong>{check.title}</strong>
                  <p>{check.detail}</p>
                </div>
              </li>
            ))}
          </ul>
        </section>

        <section className="panel" aria-label="控制项清单">
          <header className="panel__head">
            <div>
              <h2 className="panel__title"><Award size={17} /> 技术与管理控制项</h2>
              <p className="panel__sub">技术控制 {implemented} 项已落实；管理制度需由运营组织建立并通过认证审核。</p>
            </div>
          </header>
          <ul className="control-list">
            {controls.map((control) => (
              <li key={control.id} className={`control-row ${control.implemented ? 'is-done' : 'is-todo'}`}>
                <span className="control-row__mark">
                  {control.implemented ? <CheckCircle2 size={16} /> : <CircleDashed size={16} />}
                </span>
                <div>
                  <div className="control-row__title">
                    <strong>{control.title}</strong>
                    <span className={`tag ${control.implemented ? 'tag--ok' : 'tag--warn'}`}>{control.implemented ? '已落实' : '需组织落实'}</span>
                  </div>
                  <p>{control.detail}</p>
                </div>
              </li>
            ))}
          </ul>
        </section>
      </div>

      <div className="privacy-columns">
        <section className="panel" aria-label="数据保留策略">
          <header className="panel__head">
            <div>
              <h2 className="panel__title"><Clock3 size={17} /> 数据保留策略</h2>
              <p className="panel__sub">最小化留存：转换成功即删除源文件，输出到期自动清理。</p>
            </div>
          </header>
          <dl className="policy-list">
            <div><dt>单文件大小上限</dt><dd>{policy.maxFileMB} MB（超出直接拒绝，不落盘）</dd></div>
            <div><dt>大文件确认阈值</dt><dd>≥ {policy.largeFileMB} MB 先确认再上传</dd></div>
            <div><dt>STL 三角面上限</dt><dd>{policy.maxStlTriangles.toLocaleString('en-US')} 面</dd></div>
            <div><dt>单批文件数</dt><dd>最多 {policy.maxBatchFiles} 个</dd></div>
            <div><dt>压缩包内文件数</dt><dd>最多 {caps?.limits.maxArchiveFiles ?? 50} 个（ZIP / RAR / 7Z）</dd></div>
            <div><dt>成功后的源文件</dt><dd>{policy.deleteInputOnSuccess ? '立即删除' : '保留'}</dd></div>
            <div><dt>输出与记录保留</dt><dd>{policy.retentionHours} 小时后自动清理</dd></div>
          </dl>
          <p className="fine-print">
            <Info size={13} />
            转换失败的源文件会暂存到保留期结束，便于直接重试；你也可以在任务工作记录页或模型格式转换页手动移除。
          </p>
        </section>

        <section className="panel data-card" aria-label="本机数据概览" data-testid="data-card">
          <header className="panel__head">
            <div>
              <h2 className="panel__title"><Database size={17} /> 本机数据概览</h2>
              <p className="panel__sub">位于应用目录下的 <code>.openshapebridge/</code>，可随时一键清空。</p>
            </div>
          </header>
          <div className="data-total">
            <div>
              <span className="data-total__num">{formatBytes(totalBytes)}</span>
              <span className="data-total__label">当前占用 · {totalFiles} 个文件</span>
            </div>
            <button type="button" className="button button--danger" onClick={() => setConfirmOpen(true)} disabled={clearing}>
              <Trash2 size={15} /> {clearing ? '正在清除…' : '彻底清除本机数据'}
            </button>
          </div>
          <ul className="data-list">
            <li>
              <span><HardDrive size={15} /> 上传暂存</span>
              <strong>{data.uploads.files} 个 · {formatBytes(data.uploads.bytes)}</strong>
            </li>
            <li>
              <span><HardDrive size={15} /> 转换输出</span>
              <strong>{data.outputs.files} 个 · {formatBytes(data.outputs.bytes)}</strong>
            </li>
            <li>
              <span><HardDrive size={15} /> 临时文件</span>
              <strong>{data.temp.files} 个 · {formatBytes(data.temp.bytes)}</strong>
            </li>
            <li>
              <span><FileText size={15} /> 任务工作记录</span>
              <strong>{data.historyRecords} 条</strong>
            </li>
          </ul>
        </section>
      </div>

      <section className="panel docs-card" aria-label="合规文档">
        <div>
          <h2 className="panel__title"><FileText size={17} /> 配套文档</h2>
          <p className="panel__sub">
            随应用附带：<code>SECURITY.md</code>（隐私架构与威胁模型）、<code>docs/compliance-self-assessment.md</code>（ISO/IEC 27001 与 27701 控制域自评）、
            <code>compliance/certificate.json</code>（认证状态数据源）、<code>docs/third-party-notices.md</code>（第三方依赖与许可证清单）。
            认证状态只读取证书文件，未签发时不会显示任何证书编号。
          </p>
        </div>
      </section>

      <ConfirmDialog
        open={confirmOpen}
        danger
        busy={clearing}
        title="彻底清除本机数据？"
        confirmLabel="清除全部数据"
        description={(
          <>
            <p>将立即删除本机服务保存的全部内容，且<strong>无法恢复</strong>：</p>
            <ul className="confirm-list">
              <li>上传暂存文件 {data.uploads.files} 个（{formatBytes(data.uploads.bytes)}）</li>
              <li>转换输出 STP {data.outputs.files} 个（{formatBytes(data.outputs.bytes)}）</li>
              <li>临时文件 {data.temp.files} 个（{formatBytes(data.temp.bytes)}）</li>
              <li>任务工作记录 {data.historyRecords} 条</li>
            </ul>
            <p>正在转换中的任务会被终止，模型格式转换列表也会同步清空。</p>
          </>
        )}
        onConfirm={() => void handleClear()}
        onCancel={() => setConfirmOpen(false)}
      />
    </div>
  );
}

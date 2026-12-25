import { LockKeyhole, TerminalSquare } from 'lucide-react';
import { Modal } from './Modal';

/**
 * 原生 CAD 桥接说明。这里刻意不夸大：
 * SLDPRT / SLDASM / PRT / X_T / JT / SAT 是厂商专有格式，内置开源内核无法解码，
 * 必须由用户接入自己拥有合法授权的本机转换引擎。
 */
export function BridgeGuideDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  return (
    <Modal
      open={open}
      onClose={onClose}
      size="lg"
      eyebrow="原生 CAD 桥接"
      title="让 SLDPRT / X_T / JT 等格式也能在本机转换"
      footer={<button type="button" className="button button--primary" onClick={onClose} data-autofocus>知道了</button>}
    >
      <div className="guide">
        <div className="guide__callout">
          <span className="guide__callout-icon"><LockKeyhole size={18} /></span>
          <div>
            <strong>为什么需要桥接？</strong>
            <p>
              STL、IGES/IGS 与 STEP/STP 由内置引擎直接处理。SLDPRT、SLDASM、PRT、X_T、JT、SAT、3DM 属于厂商专有格式，
              需要已获合法授权的本机转换引擎（例如 DATKIT CrossManager Advanced）才能读取。
              OpenShapeBridge 不捆绑、不绕过任何商业许可，也不会把文件发送到云端转换。
            </p>
          </div>
        </div>

        <section className="guide__section">
          <div className="guide__section-head">
            <span className="guide__step">方案 A</span>
            <h3>接入 DATKIT CrossManager Advanced（命令行）</h3>
          </div>
          <p>
            请从官方渠道获取并安装 Advanced 版（免费入门版仅提供图形界面，不含 CLI 批处理）。
            然后在启动 OpenShapeBridge 前设置以下环境变量：
          </p>
          <pre className="code-block"><code>{`set CX_CROSSMANAGER_CMD=C:\\Program Files\\DATKIT\\CrossManager\\dtk_CrossManagerCmd_x64.exe
set CX_CROSSMANAGER_CONFIG=C:\\Program Files\\DATKIT\\CrossManager\\dtkConfig.dtk
set CX_CROSSMANAGER_SCHEMA=C:\\Program Files\\DATKIT\\CrossManager\\schema
npm start`}</code></pre>
          <p className="guide__fine">
            CrossManager 具体可执行文件名与输入格式名（SOLIDWORKS、PARASOLID、JT、ACIS、CREO、UNIGRAPHICS 等）随版本略有差异，请以本机安装版本为准。
            <code>.prt</code> 默认识别为 CREO，可用 <code>CX_BRIDGE_PRT_FORMAT=UNIGRAPHICS</code> 改为 NX。
          </p>
        </section>

        <section className="guide__section">
          <div className="guide__section-head">
            <span className="guide__step">方案 B</span>
            <h3>接入任意本机命令行转换器</h3>
          </div>
          <p>
            如果已有其他离线转换工具，只需提供一条命令模板。OpenShapeBridge 会把文件复制到纯英文短路径的临时目录，
            以独立参数方式调用（不经过 shell），并在结束后清理临时文件。
          </p>
          <pre className="code-block"><code>{`set CX_BRIDGE_CMD="C:\\Tools\\cadconv.exe" --in {input} --out {output} --format {format}
npm start`}</code></pre>
          <p className="guide__fine">
            模板必须同时包含 <code>{'{input}'}</code> 与 <code>{'{output}'}</code>，可选 <code>{'{format}'}</code>、<code>{'{ext}'}</code>；退出码为 0 且生成有效 STEP 才会判定成功。
          </p>
        </section>

        <div className="guide__note">
          <TerminalSquare size={16} />
          <span>修改环境变量后需要重新启动本机服务。重启后，“引擎状态”会显示“桥接已接入”，对应格式即可转换；过程中不会产生任何上传。</span>
        </div>
      </div>
    </Modal>
  );
}

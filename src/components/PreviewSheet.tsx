import { useEffect, useRef, useState } from 'react';
import * as THREE from 'three';
import { STLLoader } from 'three/examples/jsm/loaders/STLLoader.js';
import { OrbitControls } from 'three/examples/jsm/controls/OrbitControls.js';
import { Box, Check, Copy, Download, Info, ShieldAlert, Triangle, Layers3, Sparkles } from 'lucide-react';
import { Modal } from './Modal';
import { FormatBadge } from './FormatBadge';
import { copyText, formatBytes, formatDuration, shortHash, triggerDownload } from '../lib/format';
import { useApp } from '../state/AppContext';
import type { FormatKey, JobResult } from '../types';

/**
 * 预览弹窗要展示的一个文件。由 Workbench 的 openPreview() 从一行 WorkbenchItem 组装。
 *   - name / formatKey / formatLabel / size：文件基本信息。
 *   - file：浏览器内存中的源文件；为 null 时只显示信息与下载入口、不渲染三维视图。
 *     从压缩包解出的条目、或非 STL 格式（IGES / STEP / 原生 CAD）都是 null——本组件只会渲染 STL。
 *   - statusLabel / tone：状态文案与色调（done / error / progress / ready），决定顶部徽标样式。
 *   - result：转换结果摘要（已完成时），用于显示面数、引擎、指纹、质量提示。
 *   - errorMessage：失败原因（失败时）。
 *   - localTriangles：浏览器端预估的面数（转换前显示用）。
 *   - downloadUrl / durationMs：下载地址与耗时（已完成时）。
 */
export interface PreviewTarget {
  name: string;
  formatKey: FormatKey;
  formatLabel: string;
  size: number;
  file: File | null;
  statusLabel: string;
  tone: 'done' | 'error' | 'progress' | 'ready';
  result?: JobResult | null;
  errorMessage?: string;
  localTriangles?: number;
  downloadUrl?: string | null;
  durationMs?: number | null;
}

/** StlViewer 解析完成后回报给父组件的统计，显示在预览弹窗的信息区。 */
interface ViewerStats {
  triangles: number;
  vertices: number;
  /** 包围盒三轴尺寸（STL 源坐标单位，不是毫米——预览只负责看形状，单位换算是转换阶段的事）。 */
  dims: [number, number, number];
}

/**
 * 用 Three.js 在本地渲染 STL 预览；文件内容不会离开浏览器。
 *
 * 这个函数（以及整个 three.js 依赖，约 500 KB）只在本组件里用，而本组件是 React.lazy 懒加载的——
 * 用户不点「预览」就永远不会下载这部分代码。
 *
 * 生命周期：useEffect 在 file 变化时重新解析并建场景；cleanup 负责 cancel 动画帧、断开 ResizeObserver、
 * 释放 WebGL 资源与 DOM。disposed 标志处理「解析过程中组件已卸载 / file 已变化」的竞态：
 * await file.arrayBuffer() 回来后先检查 disposed，是就不再碰场景。
 *
 * 渲染参数的取舍：
 *   - 像素比上限 2：高 DPI 屏上不至于渲染 4 倍像素却看不出差别。
 *   - ACES 色调映射 + sRGB 输出：浅灰金属在浅色背景上有层次，不会一片死白。
 *   - 轮廓线只在面数 ≤ 120,000 时画：EdgesGeometry 对大模型很慢，而且面多了线也看不清。
 *   - 自动旋转在用户一拖动就关掉（controls 的 start 事件）：不要跟用户抢控制权。
 *
 * @param file 要渲染的二进制或 ASCII STL 文件
 * @param onStats 解析完成后的统计回调；解析失败时不调用，组件显示错误信息
 */
function StlViewer({ file, onStats }: { file: File; onStats: (stats: ViewerStats) => void }) {
  const containerRef = useRef<HTMLDivElement>(null);
  const [phase, setPhase] = useState<'loading' | 'ready' | 'error'>('loading');
  const [message, setMessage] = useState('');

  useEffect(() => {
    let disposed = false;
    let cleanup: () => void = () => {};
    setPhase('loading');
    setMessage('');

    (async () => {
      try {
        const buffer = await file.arrayBuffer();
        if (disposed) return;
        const geometry = new STLLoader().parse(buffer);
        const position = geometry.getAttribute('position');
        if (!position || position.count === 0) throw new Error('模型中没有可显示的三角面');

        geometry.computeBoundingBox();
        const rawBox = geometry.boundingBox;
        if (!rawBox) throw new Error('无法计算模型包围盒');
        const dims: [number, number, number] = [rawBox.max.x - rawBox.min.x, rawBox.max.y - rawBox.min.y, rawBox.max.z - rawBox.min.z];
        const triangleCount = Math.floor(position.count / 3);
        onStats({ triangles: triangleCount, vertices: position.count, dims });

        geometry.center();
        if (!geometry.getAttribute('normal')) geometry.computeVertexNormals();

        const container = containerRef.current;
        if (!container || disposed) { geometry.dispose(); return; }

        const width = Math.max(container.clientWidth, 320);
        const height = Math.max(container.clientHeight, 320);
        const renderer = new THREE.WebGLRenderer({ antialias: true, alpha: true, powerPreference: 'high-performance' });
        renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
        renderer.setSize(width, height);
        renderer.outputColorSpace = THREE.SRGBColorSpace;
        renderer.toneMapping = THREE.ACESFilmicToneMapping;
        renderer.toneMappingExposure = 1.04;
        renderer.domElement.setAttribute('aria-label', `${file.name} 的三维预览`);
        container.appendChild(renderer.domElement);

        const scene = new THREE.Scene();
        const camera = new THREE.PerspectiveCamera(34, width / height, 0.01, 10_000);

        // 冷色摄影棚布光：主光 + 冷补光 + 暖轮廓光，让浅灰金属模型在浅色背景上也有层次。
        scene.add(new THREE.HemisphereLight(0xffffff, 0xaeb8c8, 1.15));
        const keyLight = new THREE.DirectionalLight(0xffffff, 2.35);
        keyLight.position.set(6, 10, 7);
        scene.add(keyLight);
        const fillLight = new THREE.DirectionalLight(0xbdd4ff, 1.05);
        fillLight.position.set(-8, 4, -5);
        scene.add(fillLight);
        const rimLight = new THREE.DirectionalLight(0xffefd8, 0.55);
        rimLight.position.set(1, -6, -6);
        scene.add(rimLight);

        const material = new THREE.MeshStandardMaterial({ color: 0xd9e0ea, roughness: 0.4, metalness: 0.28 });
        const mesh = new THREE.Mesh(geometry, material);
        const model = new THREE.Group();
        model.add(mesh);

        // STL 通常以 Z 轴向上；旋转到 Three.js 的 Y-up，预览时更符合直觉。
        let edgeGeometry: THREE.EdgesGeometry | null = null;
        let edgeMaterial: THREE.LineBasicMaterial | null = null;
        if (triangleCount <= 120_000) {
          edgeGeometry = new THREE.EdgesGeometry(geometry, 26);
          edgeMaterial = new THREE.LineBasicMaterial({ color: 0x475569, transparent: true, opacity: 0.26 });
          model.add(new THREE.LineSegments(edgeGeometry, edgeMaterial));
        }
        model.rotation.x = -Math.PI / 2;
        scene.add(model);

        const box = new THREE.Box3().setFromObject(model);
        const sphere = box.getBoundingSphere(new THREE.Sphere());
        const radius = Math.max(sphere.radius, 0.5);

        const grid = new THREE.GridHelper(radius * 5.2, 22, 0xb9c4d4, 0xdde3eb);
        const gridMaterial = grid.material as THREE.Material;
        gridMaterial.transparent = true;
        gridMaterial.opacity = 0.55;
        grid.position.y = box.min.y - radius * 0.015;
        scene.add(grid);

        camera.position.set(radius * 1.75, radius * 1.35, radius * 2.05);
        camera.near = radius / 100;
        camera.far = radius * 60;
        camera.updateProjectionMatrix();
        camera.lookAt(0, -radius * 0.04, 0);

        const controls = new OrbitControls(camera, renderer.domElement);
        controls.target.set(0, -radius * 0.04, 0);
        controls.enableDamping = true;
        controls.dampingFactor = 0.08;
        controls.enablePan = false;
        controls.minDistance = radius * 0.75;
        controls.maxDistance = radius * 7;
        controls.autoRotate = true;
        controls.autoRotateSpeed = 1.1;
        controls.addEventListener('start', () => { controls.autoRotate = false; });
        controls.update();

        let frame = 0;
        let running = true;
        const renderFrame = () => {
          if (!running) return;
          frame = requestAnimationFrame(renderFrame);
          controls.update();
          renderer.render(scene, camera);
        };
        renderFrame();

        const resizeObserver = new ResizeObserver(() => {
          if (!container || !running) return;
          const w = Math.max(container.clientWidth, 240);
          const h = Math.max(container.clientHeight, 240);
          renderer.setSize(w, h, false);
          camera.aspect = w / h;
          camera.updateProjectionMatrix();
        });
        resizeObserver.observe(container);

        setPhase('ready');
        cleanup = () => {
          running = false;
          cancelAnimationFrame(frame);
          resizeObserver.disconnect();
          controls.dispose();
          geometry.dispose();
          material.dispose();
          edgeGeometry?.dispose();
          edgeMaterial?.dispose();
          grid.geometry.dispose();
          if (Array.isArray(grid.material)) grid.material.forEach((m) => m.dispose()); else grid.material.dispose();
          renderer.dispose();
          if (renderer.domElement.parentElement === container) container.removeChild(renderer.domElement);
        };
      } catch (error: any) {
        if (disposed) return;
        setPhase('error');
        setMessage(error?.message || '预览生成失败');
      }
    })();

    return () => {
      disposed = true;
      cleanup();
    };
  }, [file, onStats]);

  return (
    <div className="viewer-stage">
      <div ref={containerRef} className="viewer-canvas" />
      {phase === 'loading' ? (
        <div className="viewer-overlay">
          <span className="spinner" />
          <span>正在构建本地预览…</span>
        </div>
      ) : null}
      {phase === 'error' ? (
        <div className="viewer-overlay viewer-overlay--error">
          <ShieldAlert size={22} />
          <span>{message}</span>
        </div>
      ) : null}
      {phase === 'ready' ? (
        <div className="viewer-hint">拖拽旋转 · 滚轮缩放</div>
      ) : null}
    </div>
  );
}

/** 模型预览弹层：左侧三维视图，右侧转换详情与下载。 */
export function PreviewSheet({ target, onClose }: { target: PreviewTarget | null; onClose: () => void }) {
  const { notify } = useApp();
  const [viewerStats, setViewerStats] = useState<ViewerStats | null>(null);

  useEffect(() => { setViewerStats(null); }, [target?.name]);

  if (!target) return null;
  const result = target.result || null;
  const canPreview = target.formatKey === 'STL' && !!target.file;
  const sourceTriangles = result?.sourceStats?.triangles ?? viewerStats?.triangles ?? target.localTriangles;
  const hash = result?.sha256;
  const representation = result?.representation;
  // 预览测得的尺寸是 STL 原始坐标值，按用户选择的源单位显示（STEP 输出统一为 mm）。
  const sourceUnit = result?.sourceUnit || 'mm';
  const unitSuffix = sourceUnit === 'in' ? ' in' : ` ${sourceUnit}`;

  const handleCopyHash = async () => {
    if (!hash) return;
    const ok = await copyText(hash);
    notify(ok ? 'success' : 'info', ok ? '已复制 SHA-256' : '无法访问剪贴板', ok ? undefined : hash);
  };

  return (
    <Modal
      open={!!target}
      onClose={onClose}
      size="xl"
      eyebrow="模型预览"
      title={<span className="preview-title" title={target.name}>{target.name}</span>}
      className="preview-modal"
      footer={(
        <>
          <button type="button" className="button button--ghost" onClick={onClose}>关闭</button>
          {target.downloadUrl ? (
            <button type="button" className="button button--primary" onClick={() => triggerDownload(target.downloadUrl as string)}>
              <Download size={16} /> 下载 STP
            </button>
          ) : null}
        </>
      )}
    >
      <div className="preview-grid">
        <div className="preview-visual">
          {canPreview ? (
            <StlViewer file={target.file as File} onStats={setViewerStats} />
          ) : (
            <div className="preview-placeholder">
              <FormatBadge formatKey={target.formatKey} label={target.formatLabel} size="lg" />
              <strong>这个文件没有可用的三维预览</strong>
              <p>
                {target.formatKey === 'STL'
                  ? '源 STL 不在浏览器内存中（可能来自压缩包或页面刷新），无法重新绘制预览；已生成的 STP 仍可正常下载。'
                  : 'STL 以外的格式由本机 CAD 内核转换，OpenShapeBridge 不会把模型上传到任何在线查看器。'}
              </p>
            </div>
          )}
          {canPreview && viewerStats ? (
            <div className="viewer-measures" aria-label="模型尺寸（源坐标单位）">
              <span className="measure-chip">X {viewerStats.dims[0].toFixed(1)}{unitSuffix}</span>
              <span className="measure-chip">Y {viewerStats.dims[1].toFixed(1)}{unitSuffix}</span>
              <span className="measure-chip">Z {viewerStats.dims[2].toFixed(1)}{unitSuffix}</span>
            </div>
          ) : null}
        </div>

        <aside className="preview-info">
          <div className={`preview-status preview-status--${target.tone}`}>
            {target.tone === 'done' ? <Check size={15} /> : target.tone === 'error' ? <ShieldAlert size={15} /> : <Sparkles size={15} />}
            <span>{target.statusLabel}</span>
          </div>

          <div className="info-block">
            <h4><Box size={15} /> 文件</h4>
            <dl className="info-list">
              <div><dt>输入格式</dt><dd>{target.formatLabel}</dd></div>
              <div><dt>文件大小</dt><dd>{formatBytes(target.size)}</dd></div>
              {sourceTriangles ? <div><dt>源三角面</dt><dd>{sourceTriangles.toLocaleString('en-US')}</dd></div> : null}
              {target.durationMs ? <div><dt>转换用时</dt><dd>{formatDuration(target.durationMs)}</dd></div> : null}
            </dl>
          </div>

          {result ? (
            <div className="info-block">
              <h4><Layers3 size={15} /> STEP 输出</h4>
              <dl className="info-list">
                <div>
                  <dt>几何表示</dt>
                  <dd>
                    {representation === 'solid'
                      ? <span className="value-pill value-pill--solid">封闭实体</span>
                      : representation === 'surface'
                        ? <span className="value-pill value-pill--surface">曲面壳体</span>
                        : '—'}
                  </dd>
                </div>
                <div><dt>单位处理</dt><dd>{result.sourceUnit ? `源 ${result.sourceUnit} → STEP ${result.outputUnit || 'mm'} (×${result.unitScale ?? 1})` : '沿用源文件单位'}</dd></div>
                <div><dt>STEP 面片</dt><dd>{result.faces ? result.faces.toLocaleString('en-US') : '—'}</dd></div>
                {result.sourceStats?.vertices ? <div><dt>焊后顶点</dt><dd>{result.sourceStats.vertices.toLocaleString('en-US')}</dd></div> : null}
                <div><dt>输出体积</dt><dd>{formatBytes(result.bytes)}</dd></div>
                <div><dt>转换引擎</dt><dd className="dd-wrap">{result.engine}</dd></div>
              </dl>
            </div>
          ) : null}

          {target.tone === 'error' && target.errorMessage ? (
            <div className="preview-error">
              <Info size={16} />
              <span>{target.errorMessage}</span>
            </div>
          ) : null}

          {result?.warnings?.length ? (
            <div className="preview-warnings">
              <h4><Triangle size={14} /> 质量提示</h4>
              <ul>
                {result.warnings.map((warning, index) => <li key={index}>{warning}</li>)}
              </ul>
            </div>
          ) : null}

          {hash ? (
            <div className="info-block">
              <h4>输出指纹</h4>
              <button type="button" className="hash-row" onClick={handleCopyHash} title="点击复制完整 SHA-256">
                <span className="mono">{shortHash(hash, 22)}</span>
                <Copy size={14} />
              </button>
              <p className="info-fine">SHA-256 由本机计算，可用于交付时核对文件一致性。</p>
            </div>
          ) : null}
        </aside>
      </div>
    </Modal>
  );
}

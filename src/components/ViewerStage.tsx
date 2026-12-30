import { useEffect, useRef, useState } from 'react';
import * as THREE from 'three';
import { STLLoader } from 'three/examples/jsm/loaders/STLLoader.js';
import { OBJLoader } from 'three/examples/jsm/loaders/OBJLoader.js';
import { PLYLoader } from 'three/examples/jsm/loaders/PLYLoader.js';
import { GLTFLoader } from 'three/examples/jsm/loaders/GLTFLoader.js';
// Three.js 实际导出的类名是 ThreeMFLoader（并非 3MFLoader，后者不能作为 TS 标识符）。
import { ThreeMFLoader } from 'three/examples/jsm/loaders/3MFLoader.js';
import { OrbitControls } from 'three/examples/jsm/controls/OrbitControls.js';
import { AlertTriangle, Loader2 } from 'lucide-react';
import { aciColor, parseDxf } from '../lib/dxf';
import type { FormatKey } from '../types';

/** 查看器渲染源：浏览器原始字节、后端三角化 STL，或 DXF 文本。 */
export interface ViewerSource {
  name: string;
  formatKey: FormatKey;
  /** raw = 原始文件；stl-preview = 后端 STL 网格；dxf-preview = 后端 DXF 图纸；risk-mesh = 打印风险着色；cnc-mesh = CNC 问题位置着色（同为 OSBRISK1，色板不同）。 */
  sourceKind: 'raw' | 'stl-preview' | 'dxf-preview' | 'risk-mesh' | 'cnc-mesh';
  data: ArrayBuffer | string;
  /** 后端给出的解码引擎名称（仅预览格式有）。 */
  engine?: string;
  /** 后端给出的三角面数（仅 STL 预览有）。 */
  hintTriangles?: number;
}

export type ViewerMode = '3d' | '2d';

/** 渲染完成的统计信息，交由查看器页面显示在信息栏。 */
export interface ViewerStats {
  mode: ViewerMode;
  triangles?: number;
  vertices?: number;
  dims?: [number, number, number];
  entities?: number;
  layers?: number;
  width?: number;
  height?: number;
  skipped?: Record<string, number>;
}

interface StageProps {
  source: ViewerSource;
  mode: ViewerMode;
  wireframe: boolean;
  autoRotate: boolean;
  /** 每次点击「适配视图」递增，用于触发相机 / 画布复位。 */
  fitSignal: number;
  onStats: (stats: ViewerStats) => void;
}

/** 把 ViewerSource 解析成 Three.js 可渲染的对象；不支持或语法错误时抛出中文错误。 */
async function parseThreeSource(source: ViewerSource): Promise<{ object: THREE.Object3D; triangles: number; vertices: number }> {
  const buffer = typeof source.data === 'string' ? new TextEncoder().encode(source.data).buffer : source.data;
  // 着色网格（打印风险 / CNC 制造分析共用 OSBRISK1 格式）：
  // 8B 魔数 + uint32 面数 + float32 坐标(面数×9) + uint8 等级(0/1/2)。
  if (source.sourceKind === 'risk-mesh' || source.sourceKind === 'cnc-mesh') {
    if (buffer.byteLength < 12) throw new Error('着色网格数据不完整');
    const magic = new TextDecoder().decode(new Uint8Array(buffer, 0, 8));
    if (magic !== 'OSBRISK1') throw new Error('着色网格格式无效');
    const view = new DataView(buffer);
    const count = view.getUint32(8, true);
    const levelOffset = 12 + count * 36;
    if (count <= 0) throw new Error('模型中没有可显示的三角面');
    if (buffer.byteLength < levelOffset + count) throw new Error('着色网格数据不完整');
    const positions = new Float32Array(buffer, 12, count * 9);
    const levels = new Uint8Array(buffer, levelOffset, count);
    const colors = new Float32Array(count * 9);
    // 打印风险：低风险绿、中风险橙、高风险红；
    // CNC 制造分析：正常金属灰蓝、中风险橙、高风险红（与界面图例一致）。
    const palette: [number, number, number][] = source.sourceKind === 'cnc-mesh'
      ? [
          [0.55, 0.63, 0.72],
          [0.96, 0.62, 0.18],
          [0.9, 0.24, 0.28],
        ]
      : [
          [0.16, 0.74, 0.55],
          [0.96, 0.66, 0.22],
          [0.9, 0.28, 0.3],
        ];
    for (let i = 0; i < count; i++) {
      const c = palette[levels[i]] || palette[1];
      for (let k = 0; k < 3; k++) {
        const idx = (i * 3 + k) * 3;
        colors[idx] = c[0];
        colors[idx + 1] = c[1];
        colors[idx + 2] = c[2];
      }
    }
    const geometry = new THREE.BufferGeometry();
    geometry.setAttribute('position', new THREE.BufferAttribute(new Float32Array(positions), 3));
    geometry.setAttribute('color', new THREE.BufferAttribute(colors, 3));
    geometry.computeVertexNormals();
    const material = new THREE.MeshStandardMaterial({ vertexColors: true, roughness: 0.55, metalness: 0.08 });
    return { object: new THREE.Mesh(geometry, material), triangles: count, vertices: count * 3 };
  }
  // 后端生成的预览与 STL 原始文件统一交给 STLLoader（它同时支持二进制与 ASCII）。
  if (source.sourceKind === 'stl-preview' || source.formatKey === 'STL') {
    const geometry = new STLLoader().parse(buffer);
    const count = geometry.getAttribute('position')?.count || 0;
    if (count === 0) throw new Error('模型中没有可显示的三角面');
    return { object: new THREE.Mesh(geometry, new THREE.MeshStandardMaterial({ color: 0xd9e0ea, roughness: 0.4, metalness: 0.28 })), triangles: Math.floor(count / 3), vertices: count };
  }
  switch (source.formatKey) {
    case 'OBJ': {
      const text = new TextDecoder('utf-8', { fatal: false }).decode(buffer);
      const group = new OBJLoader().parse(text);
      if (!group.children.length) throw new Error('OBJ 文件中没有可显示的网格');
      return { object: group, ...countObject(group) };
    }
    case 'PLY': {
      const geometry = new PLYLoader().parse(buffer);
      const count = geometry.getAttribute('position')?.count || 0;
      if (count === 0) throw new Error('PLY 文件中没有顶点数据');
      const material = new THREE.PointsMaterial({ color: 0x3a6bd6, size: 0.06, sizeAttenuation: true });
      // 有面索引时按网格渲染，纯点云按 Points 渲染。
      const object = geometry.index || geometry.getAttribute('normal')
        ? new THREE.Mesh(geometry, new THREE.MeshStandardMaterial({ color: 0xd9e0ea, roughness: 0.42, metalness: 0.25 }))
        : new THREE.Points(geometry, material);
      return { object, ...countObject(object) };
    }
    case 'GLB':
    case 'GLTF': {
      // GLTFLoader 在 parse 时会解析内嵌 buffer / 贴图；外链资源会走同源请求（CSP 禁止外部主机）。
      const gltf = await new GLTFLoader().parseAsync(buffer, '');
      if (!gltf.scene.children.length) throw new Error('glTF 场景中没有可显示的节点');
      return { object: gltf.scene, ...countObject(gltf.scene) };
    }
    case '3MF': {
      const group = new ThreeMFLoader().parse(buffer);
      if (!group.children.length) throw new Error('3MF 文件中没有可显示的对象');
      return { object: group, ...countObject(group) };
    }
    default:
      throw new Error(`浏览器无法直接解析 .${source.formatKey.toLowerCase()} 原始文件，请使用本机预览通道`);
  }
}

/** 遍历场景统计三角面数与顶点数（同时兼容 Mesh / Line / Points）。 */
function countObject(root: THREE.Object3D): { triangles: number; vertices: number } {
  let triangles = 0;
  let vertices = 0;
  root.traverse((node) => {
    const anyNode = node as THREE.Mesh;
    const geom = anyNode.geometry as THREE.BufferGeometry | undefined;
    if (!geom) return;
    const pos = geom.getAttribute('position');
    if (pos) vertices += pos.count;
    if (geom.index) triangles += Math.floor(geom.index.count / 3);
    else if (pos) triangles += Math.floor(pos.count / 3);
  });
  return { triangles, vertices };
}

/** 给场景里所有网格材质切换线框显示；保留原材质的其他视觉属性。 */
function setWireframe(root: THREE.Object3D, enabled: boolean): void {
  root.traverse((node) => {
    const mesh = node as THREE.Mesh;
    if (!mesh.isMesh || !mesh.material) return;
    const mats = Array.isArray(mesh.material) ? mesh.material : [mesh.material];
    mats.forEach((m) => {
      if ('wireframe' in m) (m as THREE.MeshStandardMaterial).wireframe = enabled;
    });
  });
}

/**
 * 三维渲染舞台：使用 Three.js 在本地解析并渲染模型。
 * 与模型格式转换预览弹窗相比，这里额外支持 OBJ / PLY / GLB / GLTF / 3MF 与后端三角化 STL，
 * 并通过 ref 响应「线框 / 自动旋转 / 适配视图」切换，避免每次点按钮都重新解析大文件。
 */
function ThreeStage({ source, wireframe, autoRotate, fitSignal, onStats }: Omit<StageProps, 'mode'>) {
  const containerRef = useRef<HTMLDivElement>(null);
  const [phase, setPhase] = useState<'loading' | 'ready' | 'error'>('loading');
  const [message, setMessage] = useState('');

  // 场景对象放在 ref 里，供工具栏按钮直接操作而不触发重解析。
  const sceneRef = useRef<THREE.Scene | null>(null);
  const cameraRef = useRef<THREE.PerspectiveCamera | null>(null);
  const controlsRef = useRef<OrbitControls | null>(null);
  const modelRef = useRef<THREE.Group | null>(null);
  const radiusRef = useRef(1);
  const fitRef = useRef<() => void>(() => {});

  useEffect(() => {
    let disposed = false;
    let cleanup: () => void = () => {};
    setPhase('loading');
    setMessage('');

    (async () => {
      try {
        const parsed = await parseThreeSource(source);
        if (disposed) return;
        const container = containerRef.current;
        if (!container) return;

        parsed.object.updateMatrixWorld(true);
        parsed.object.traverse((node) => {
          const m = node as THREE.Mesh;
          if (m.isMesh && m.geometry && !m.geometry.getAttribute('normal')) m.geometry.computeVertexNormals();
          // GLB / 3MF 自带材质，STL / OBJ（无 mtl）则给一个柔和的默认金属材质。
          if (m.isMesh && (!m.material || (Array.isArray(m.material) && m.material.length === 0))) {
            m.material = new THREE.MeshStandardMaterial({ color: 0xd9e0ea, roughness: 0.4, metalness: 0.28 });
          }
        });

        // 包围盒取模型整体尺寸，再把模型居中到原点，旋转缩放都围绕中心进行。
        const rawBox = new THREE.Box3().setFromObject(parsed.object);
        if (rawBox.isEmpty()) throw new Error('无法计算模型包围盒');
        const dims: [number, number, number] = [
          rawBox.max.x - rawBox.min.x, rawBox.max.y - rawBox.min.y, rawBox.max.z - rawBox.min.z,
        ];
        const center = rawBox.getCenter(new THREE.Vector3());
        const model = new THREE.Group();
        parsed.object.position.sub(center);
        model.add(parsed.object);
        // 多数 CAD / STL 以 Z 轴向上，转到 Three.js 的 Y-up 更符合直觉。
        if (source.formatKey !== 'GLB' && source.formatKey !== 'GLTF') model.rotation.x = -Math.PI / 2;

        // 线框轮廓只在面数适中时绘制：EdgesGeometry 对大模型很慢，且面多了也看不清。
        const showEdges = parsed.triangles > 0 && parsed.triangles <= 120_000;
        const edgeGeoms: THREE.EdgesGeometry[] = [];
        const edgeMats: THREE.LineBasicMaterial[] = [];
        if (showEdges) {
          parsed.object.traverse((node) => {
            const m = node as THREE.Mesh;
            if (!m.isMesh || !m.geometry) return;
            const eg = new THREE.EdgesGeometry(m.geometry, 26);
            const em = new THREE.LineBasicMaterial({ color: 0x475569, transparent: true, opacity: 0.22 });
            edgeGeoms.push(eg);
            edgeMats.push(em);
            const lines = new THREE.LineSegments(eg, em);
            lines.position.copy(m.position);
            lines.rotation.copy(m.rotation);
            lines.scale.copy(m.scale);
            m.parent?.add(lines);
          });
        }

        model.updateMatrixWorld(true);
        const box = new THREE.Box3().setFromObject(model);
        const sphere = box.getBoundingSphere(new THREE.Sphere());
        const radius = Math.max(sphere.radius, 0.5);
        radiusRef.current = radius;
        onStats({
          mode: '3d',
          triangles: source.hintTriangles || parsed.triangles,
          vertices: parsed.vertices,
          dims,
        });

        const width = Math.max(container.clientWidth, 320);
        const height = Math.max(container.clientHeight, 320);
        const renderer = new THREE.WebGLRenderer({ antialias: true, alpha: true, powerPreference: 'high-performance' });
        renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
        renderer.setSize(width, height);
        renderer.outputColorSpace = THREE.SRGBColorSpace;
        renderer.toneMapping = THREE.ACESFilmicToneMapping;
        renderer.toneMappingExposure = 1.04;
        renderer.domElement.setAttribute('aria-label', `${source.name} 的三维预览`);
        container.appendChild(renderer.domElement);

        const scene = new THREE.Scene();
        scene.add(new THREE.HemisphereLight(0xffffff, 0xaeb8c8, 1.15));
        const key = new THREE.DirectionalLight(0xffffff, 2.35);
        key.position.set(6, 10, 7);
        scene.add(key);
        const fill = new THREE.DirectionalLight(0xbdd4ff, 1.05);
        fill.position.set(-8, 4, -5);
        scene.add(fill);
        const rim = new THREE.DirectionalLight(0xffefd8, 0.55);
        rim.position.set(1, -6, -6);
        scene.add(rim);
        scene.add(model);

        const grid = new THREE.GridHelper(radius * 5.2, 22, 0xb9c4d4, 0xdde3eb);
        const gridMat = grid.material as THREE.Material;
        gridMat.transparent = true;
        gridMat.opacity = 0.55;
        grid.position.y = box.min.y - radius * 0.015;
        scene.add(grid);

        const camera = new THREE.PerspectiveCamera(34, width / height, radius / 100, radius * 60);
        const controls = new OrbitControls(camera, renderer.domElement);
        controls.target.set(0, -radius * 0.04, 0);
        controls.enableDamping = true;
        controls.dampingFactor = 0.08;
        controls.minDistance = radius * 0.6;
        controls.maxDistance = radius * 8;
        controls.autoRotate = autoRotate;
        controls.autoRotateSpeed = 1.1;
        controls.addEventListener('start', () => { controls.autoRotate = false; });
        setWireframe(model, wireframe);

        const fit = () => {
          camera.position.set(radius * 1.75, radius * 1.35, radius * 2.05);
          controls.target.set(0, -radius * 0.04, 0);
          controls.update();
        };
        fit();
        fitRef.current = fit;
        sceneRef.current = scene;
        cameraRef.current = camera;
        controlsRef.current = controls;
        modelRef.current = model;

        let frame = 0;
        let running = true;
        const renderFrame = () => {
          if (!running) return;
          frame = requestAnimationFrame(renderFrame);
          controls.update();
          renderer.render(scene, camera);
        };
        renderFrame();

        const ro = new ResizeObserver(() => {
          if (!running) return;
          const w = Math.max(container.clientWidth, 240);
          const h = Math.max(container.clientHeight, 240);
          renderer.setSize(w, h, false);
          camera.aspect = w / h;
          camera.updateProjectionMatrix();
        });
        ro.observe(container);

        setPhase('ready');
        cleanup = () => {
          running = false;
          cancelAnimationFrame(frame);
          ro.disconnect();
          controls.dispose();
          parsed.object.traverse((node) => {
            const m = node as THREE.Mesh;
            if (m.isMesh || (node as THREE.Points).isPoints) {
              m.geometry?.dispose();
              if (Array.isArray(m.material)) m.material.forEach((mat) => mat.dispose());
              else m.material?.dispose();
            }
          });
          edgeGeoms.forEach((g) => g.dispose());
          edgeMats.forEach((m) => m.dispose());
          grid.geometry.dispose();
          if (Array.isArray(grid.material)) grid.material.forEach((m) => m.dispose()); else grid.material.dispose();
          renderer.dispose();
          if (renderer.domElement.parentElement === container) container.removeChild(renderer.domElement);
          sceneRef.current = cameraRef.current = controlsRef.current = modelRef.current = null;
        };
      } catch (error) {
        if (disposed) return;
        setPhase('error');
        setMessage(error instanceof Error ? error.message : '无法解析该模型');
      }
    })();
    return () => { disposed = true; cleanup(); };
    // source 变化时才重新解析；wireframe / autoRotate / fitSignal 由下面的独立 effect 处理。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [source]);

  useEffect(() => { if (modelRef.current) setWireframe(modelRef.current, wireframe); }, [wireframe]);
  useEffect(() => { if (controlsRef.current) controlsRef.current.autoRotate = autoRotate; }, [autoRotate]);
  useEffect(() => { if (fitSignal > 0) fitRef.current(); }, [fitSignal]);

  return (
    <div className="viewer-stage">
      <div ref={containerRef} className="viewer-canvas" />
      {phase === 'loading' ? (
        <div className="viewer-overlay"><Loader2 size={22} className="spin" /><span>正在本地解析三维模型…</span></div>
      ) : null}
      {phase === 'error' ? (
        <div className="viewer-overlay viewer-overlay--error"><AlertTriangle size={22} /><span>{message}</span></div>
      ) : null}
      {phase === 'ready' ? <div className="viewer-hint">拖拽旋转 · 滚轮缩放 · 右键平移</div> : null}
    </div>
  );
}

/** 二维 DXF 图纸渲染舞台：Canvas 2D 自绘图元，支持拖拽平移、滚轮缩放与适配视图。 */
function DxfStage({ source, fitSignal, onStats }: Pick<StageProps, 'source' | 'fitSignal' | 'onStats'>) {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const [phase, setPhase] = useState<'loading' | 'ready' | 'error'>('loading');
  const [message, setMessage] = useState('');
  const docRef = useRef<ReturnType<typeof parseDxf> | null>(null);
  const viewRef = useRef({ scale: 1, panX: 0, panY: 0 });
  const drawRef = useRef<() => void>(() => {});
  const fitRef = useRef<() => void>(() => {});
  const dragRef = useRef<{ x: number; y: number } | null>(null);

  useEffect(() => {
    setPhase('loading');
    setMessage('');
    try {
      const text = typeof source.data === 'string'
        ? source.data
        : new TextDecoder('utf-8', { fatal: false }).decode(source.data);
      const doc = parseDxf(text);
      if (doc.entities.length === 0) throw new Error('未在该 DXF 文件中找到可显示的二维图元');
      docRef.current = doc;
      onStats({
        mode: '2d',
        entities: doc.entities.length,
        layers: doc.layers.length,
        width: doc.bounds.maxX - doc.bounds.minX,
        height: doc.bounds.maxY - doc.bounds.minY,
        skipped: doc.skipped,
      });
      setPhase('ready');
      // 画布挂载后由下面的 effect 触发首帧绘制与适配。
      drawRef.current();
    } catch (error) {
      setPhase('error');
      setMessage(error instanceof Error ? error.message : '无法解析该 DXF 图纸');
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [source]);

  useEffect(() => {
    const canvas = canvasRef.current;
    const container = canvas?.parentElement;
    if (!canvas || !container) return;

    const fit = () => {
      const doc = docRef.current;
      if (!doc) return;
      const w = Math.max(container.clientWidth, 240);
      const h = Math.max(container.clientHeight, 240);
      const spanX = Math.max(doc.bounds.maxX - doc.bounds.minX, 1e-6);
      const spanY = Math.max(doc.bounds.maxY - doc.bounds.minY, 1e-6);
      viewRef.current = {
        scale: Math.min((w * 0.82) / spanX, (h * 0.82) / spanY),
        panX: 0,
        panY: 0,
      };
      draw();
    };

    const draw = () => {
      const doc = docRef.current;
      const ctx = canvas.getContext('2d');
      if (!doc || !ctx) return;
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      const w = Math.max(container.clientWidth, 240);
      const h = Math.max(container.clientHeight, 240);
      if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
        canvas.width = Math.round(w * dpr);
        canvas.height = Math.round(h * dpr);
      }
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, w, h);

      const { scale, panX, panY } = viewRef.current;
      const cx = (doc.bounds.minX + doc.bounds.maxX) / 2;
      const cy = (doc.bounds.minY + doc.bounds.maxY) / 2;
      const toX = (x: number) => (x - cx) * scale + w / 2 + panX;
      const toY = (y: number) => h / 2 - (y - cy) * scale + panY;

      // 淡灰网格 + 中心十字线，给工程图纸一个安静的参照系。
      const gridStep = Math.pow(10, Math.floor(Math.log10(Math.max(40 / scale, 1e-6))));
      const stepPx = gridStep * scale;
      ctx.strokeStyle = '#eef1f6';
      ctx.lineWidth = 1;
      ctx.beginPath();
      for (let x = w / 2 + panX + (stepPx - (((w / 2 + panX) % stepPx) + stepPx) % stepPx); x < w; x += stepPx) {
        ctx.moveTo(x, 0); ctx.lineTo(x, h);
      }
      for (let y = h / 2 + panY + (stepPx - (((h / 2 + panY) % stepPx) + stepPx) % stepPx); y < h; y += stepPx) {
        ctx.moveTo(0, y); ctx.lineTo(w, y);
      }
      ctx.stroke();

      ctx.strokeStyle = '#cbd5e5';
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(w / 2 + panX - 7, h / 2 + panY); ctx.lineTo(w / 2 + panX + 7, h / 2 + panY);
      ctx.moveTo(w / 2 + panX, h / 2 + panY - 7); ctx.lineTo(w / 2 + panX, h / 2 + panY + 7);
      ctx.stroke();

      ctx.lineWidth = 1.35;
      ctx.lineJoin = 'round';
      ctx.lineCap = 'round';
      for (const e of doc.entities) {
        ctx.strokeStyle = aciColor(e.color);
        ctx.fillStyle = aciColor(e.color);
        switch (e.type) {
          case 'LINE':
            ctx.beginPath(); ctx.moveTo(toX(e.x1), toY(e.y1)); ctx.lineTo(toX(e.x2), toY(e.y2)); ctx.stroke();
            break;
          case 'POLYLINE':
            if (e.points.length < 2) break;
            ctx.beginPath();
            ctx.moveTo(toX(e.points[0][0]), toY(e.points[0][1]));
            for (let i = 1; i < e.points.length; i++) ctx.lineTo(toX(e.points[i][0]), toY(e.points[i][1]));
            if (e.closed) ctx.closePath();
            ctx.stroke();
            break;
          case 'CIRCLE':
            ctx.beginPath();
            ctx.arc(toX(e.cx), toY(e.cy), Math.max(e.r * scale, 0.5), 0, Math.PI * 2);
            ctx.stroke();
            break;
          case 'ARC': {
            let start = (e.startAngle * Math.PI) / 180;
            let end = (e.endAngle * Math.PI) / 180;
            if (end <= start) end += Math.PI * 2;
            // Canvas Y 向下，DXF 角度按 Y 向上逆时针，因此取反并用 anticlockwise=true。
            ctx.beginPath();
            ctx.arc(toX(e.cx), toY(e.cy), Math.max(e.r * scale, 0.5), -start, -end, true);
            ctx.stroke();
            break;
          }
          case 'ELLIPSE': {
            const steps = 64;
            const span = e.endParam - e.startParam || Math.PI * 2;
            ctx.beginPath();
            for (let i = 0; i <= steps; i++) {
              const t = e.startParam + (span * i) / steps;
              const x = e.cx + e.majorX * Math.cos(t) * Math.cos(t) - e.ratio * e.majorY * Math.sin(t) * Math.sin(t);
              const y = e.cy + e.majorX * Math.cos(t) * Math.sin(t) + e.ratio * e.majorY * Math.sin(t) * Math.cos(t);
              if (i === 0) ctx.moveTo(toX(x), toY(y)); else ctx.lineTo(toX(x), toY(y));
            }
            ctx.stroke();
            break;
          }
          case 'TEXT': {
            const fontSize = Math.max(Math.min(e.height * scale, 28), 7);
            ctx.font = `${fontSize}px -apple-system, BlinkMacSystemFont, "Helvetica Neue", sans-serif`;
            ctx.save();
            ctx.translate(toX(e.x), toY(e.y));
            ctx.rotate((-e.rotation * Math.PI) / 180);
            ctx.fillText(e.text, 0, 0);
            ctx.restore();
            break;
          }
          case 'POINT':
            ctx.beginPath();
            ctx.arc(toX(e.x), toY(e.y), 1.8, 0, Math.PI * 2);
            ctx.fill();
            break;
        }
      }
    };

    drawRef.current = draw;
    fitRef.current = fit;
    fit();
    const ro = new ResizeObserver(draw);
    ro.observe(container);

    const onPointerDown = (ev: PointerEvent) => {
      dragRef.current = { x: ev.clientX, y: ev.clientY };
      canvas.setPointerCapture(ev.pointerId);
    };
    const onPointerMove = (ev: PointerEvent) => {
      if (!dragRef.current) return;
      viewRef.current.panX += ev.clientX - dragRef.current.x;
      viewRef.current.panY += ev.clientY - dragRef.current.y;
      dragRef.current = { x: ev.clientX, y: ev.clientY };
      draw();
    };
    const onPointerUp = () => { dragRef.current = null; };
    const onWheel = (ev: WheelEvent) => {
      ev.preventDefault();
      const rect = canvas.getBoundingClientRect();
      const mx = ev.clientX - rect.left;
      const my = ev.clientY - rect.top;
      const v = viewRef.current;
      const factor = ev.deltaY < 0 ? 1.12 : 1 / 1.12;
      // 以鼠标所在位置为缩放锚点，缩放时图纸不会“跑掉”。
      v.panX = mx - (mx - v.panX) * factor;
      v.panY = my - (my - v.panY) * factor;
      v.scale = Math.max(v.scale * factor, 1e-6);
      draw();
    };
    canvas.addEventListener('pointerdown', onPointerDown);
    canvas.addEventListener('pointermove', onPointerMove);
    canvas.addEventListener('pointerup', onPointerUp);
    canvas.addEventListener('pointercancel', onPointerUp);
    canvas.addEventListener('wheel', onWheel, { passive: false });

    return () => {
      ro.disconnect();
      canvas.removeEventListener('pointerdown', onPointerDown);
      canvas.removeEventListener('pointermove', onPointerMove);
      canvas.removeEventListener('pointerup', onPointerUp);
      canvas.removeEventListener('pointercancel', onPointerUp);
      canvas.removeEventListener('wheel', onWheel);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [source]);

  useEffect(() => { if (fitSignal > 0 && docRef.current) fitRef.current(); }, [fitSignal]);

  return (
    <div className="viewer-stage">
      <canvas ref={canvasRef} className="viewer-canvas viewer-canvas--2d" aria-label={`${source.name} 的二维图纸预览`} />
      {phase === 'loading' ? (
        <div className="viewer-overlay"><Loader2 size={22} className="spin" /><span>正在本地解析二维图纸…</span></div>
      ) : null}
      {phase === 'error' ? (
        <div className="viewer-overlay viewer-overlay--error"><AlertTriangle size={22} /><span>{message}</span></div>
      ) : null}
      {phase === 'ready' ? <div className="viewer-hint">拖拽平移 · 滚轮缩放</div> : null}
    </div>
  );
}

/** 统一渲染入口：按 mode 分派给三维或二维舞台。 */
export function ViewerStage(props: StageProps) {
  return props.mode === '2d' ? <DxfStage {...props} /> : <ThreeStage {...props} />;
}

/**
 * 前后端共享的数据结构定义 —— 本项目唯一的「接口契约」文件。
 *
 * 这里的每一个接口都精确对应后端的一个 JSON 响应结构：
 *   - Go 版：go-backend/internal/server/*.go 里各 handle* 方法写出的 map / struct
 *   - Node 版：server/*.mjs 里对应的响应对象（两版契约相同，前端不用改就能切换）
 *
 * 修改规则（很重要）：
 *   1. 后端改了任何接口字段，**必须同步改这里**。`npm run build` 会跑 `tsc --noEmit`，
 *      类型不匹配会直接报错——这正是本文件存在的意义：让契约漂移在编译期暴露，而不是在运行时变成 undefined。
 *   2. 后端用 `omitempty` 或可能为 null 的字段，这里要标成可选（`?:`）或可空（`| null`），
 *      不能假设它一定存在。
 *   3. 只放类型，不放运行时代码；本文件在编译后不产生任何 JS。
 */

/* ------------------------------------------------------------------ *
 *  格式与能力（GET /api/capabilities）
 * ------------------------------------------------------------------ */

/**
 * 输入格式的内部标识。与后端 engine.FORMATS 的 Key 一一对应。
 * 新增输入格式时要在这里加一个成员，否则 Workbench 的格式表会有类型错误。
 */
export type FormatKey =
  | 'STEP' | 'STL' | 'OBJ' | '3MF' | 'PLY' | 'GLB' | 'IGES' | 'X_T' | 'SAT'
  | '3DM' | 'GLTF' | 'JT' | 'PRT' | 'SLDPRT' | 'SLDASM' | 'IFC' | 'DWG' | 'DXF';

/** 查看器解码链路，与后端 Format.ViewEngine 一一对应。 */
export type ViewEngine = 'browser' | 'canvas' | 'occt' | 'ifc' | 'bridge' | 'external';

/**
 * 输出格式的内部标识。与后端 engine.OUTPUT_FORMATS 的 Key 一一对应。
 * 作为 POST /api/convert 请求体 outputFormat 字段的取值。
 */
export type OutputFormatKey = 'STP' | 'STL' | 'X_T' | 'IGES' | 'SAT' | 'WRL' | 'C4D' | 'DXF' | '3DM';

/** 一种输入格式（对应后端 engine.Format）。 */
export interface FormatInfo {
  /** 格式标识，见 FormatKey。 */
  key: FormatKey;
  /** 短标签，显示在格式徽标上（如 "IGES"）。 */
  label: string;
  /** 完整名称，用于提示文案（如 "IGES 曲面"）。 */
  name: string;
  /** 可接受的扩展名（小写、不含点）。同一格式可有多个别名。 */
  exts: string[];
  /**
   * 是否由本仓库自带引擎处理。false 表示必须由本机桥接引擎处理（SolidWorks / Creo / Parasolid 等商业格式）。
   * 前端据此决定上传后是直接创建任务，还是停在「需授权桥接」状态。
   */
  builtin: boolean;
  /** 面向用户的一句话转换说明。 */
  note: string;
  /** 查看器的解码链路；决定前端读原始文件还是请求 /api/preview。 */
  viewEngine?: ViewEngine;
  /** 查看器默认视图：'3d' 三维模型，'2d' 二维图纸。 */
  viewMode?: '3d' | '2d';
  /** 查看器中对解码方式的如实说明。 */
  viewNote?: string;
}

/**
 * 一种可选的输出格式（对应后端 engine.OutputFormat）。
 * 模型格式转换页的「选择输出格式」卡片组按 outputFormats 数组顺序渲染。
 */
export interface OutputFormatInfo {
  key: OutputFormatKey;
  /** 卡片上的短标签（如 "STP"、"IGES"）。 */
  label: string;
  /** 输出文件扩展名（小写、不含点）。决定下载按钮文案「下载 XX」与落盘文件名。 */
  ext: string;
  /** 完整名称（如 "STEP AP214 标准模型"）。 */
  name: string;
  /**
   * 'ready'：本机可直接写出。
   * 'bridge-required'：商业专有格式，需用户自备授权桥接引擎；未接入时任务会以 E_BRIDGE_REQUIRED 失败。
   */
  status: 'ready' | 'bridge-required';
  /** 卡片角标文案（如「热门」「桥接」），后端 omitempty，可能不存在。 */
  badge?: string;
  /** 面向用户的一句话说明，卡片上直接显示。 */
  note: string;
}

/** 桥接引擎的接入状态（对应后端 engine.BridgeInfo）。 */
export interface BridgeInfo {
  /** 是否已配置好可用的桥接引擎。false 时所有非 builtin 输入与 bridge-required 输出都会被拒绝。 */
  configured: boolean;
  /** 'custom'（CX_BRIDGE_CMD）/ 'crossmanager'（CrossManager CLI）/ null（未配置）。 */
  kind: 'custom' | 'crossmanager' | null;
  /** 引擎短名，出现在错误信息里（「当前未接入桥接引擎」）。 */
  label: string;
  /** 面向用户的状态说明，显示在「引擎状态」卡片。 */
  detail: string;
  /** 未配置或配置有误时的接入建议，显示在错误提示下方。 */
  hint: string;
}

/** 右侧「引擎状态」卡片的一行。后端固定给九行：STL / IGES / STEP / 3DM / 网格 / IFC / DXF / DWG / 原生 CAD。 */
export interface EngineInfo {
  id: 'stl' | 'iges' | 'step' | '3dm' | 'mesh' | 'ifc' | 'dxf' | 'dwg' | 'native';
  /** 引擎显示名（如 "STL → STP"）。 */
  label: string;
  /** 'ready' 可用；'bridge-required' 需接入桥接；'decoder-required' 需外部解码器（DWG → DXF）。 */
  status: 'ready' | 'bridge-required' | 'decoder-required';
  /** 状态标签（如「内置」「需桥接引擎」）。 */
  tag: string;
  /** 一句话说明该引擎做什么。 */
  detail: string;
  /** 该引擎负责的输入格式 Key 列表。 */
  formats: string[];
}

/** 一种可选的 STL 源坐标单位（对应后端 engine.Unit）。 */
export interface UnitInfo {
  /** 单位短标识（mm / cm / m / in），也是提交任务时 unit 字段的取值。 */
  key: string;
  /** 界面显示名（如「毫米 (mm)」）。 */
  label: string;
  /** 乘以源坐标得到毫米的系数。 */
  scaleToMm: number;
}

/**
 * 能力表 —— 前端渲染首屏所需的全部信息（GET /api/capabilities）。
 *
 * 页面不硬编码任何格式或限额：支持哪些扩展名、几种输出格式、各引擎是否就绪、单文件上限多少，
 * 全部来自这里。这样新增格式只需改后端，页面自动跟上（需求 §19 的可扩展要求）。
 * AppContext 在首次加载时拉一次；Workbench 在 caps 为 null 时不渲染。
 */
export interface Capabilities {
  ok: true;
  /** 应用名与版本（启动横幅同源）。 */
  app: { name: string; version: string };
  /**
   * 部署模式（可选，Node 回退后端不提供时视为 local）：
   * local = 本机回环零上传；server = 需访问令牌、文件仅在部署者的服务器上处理。
   * 隐私文案与登录门据此切换（见 src/lib/deploy.ts）。
   */
  deployMode?: 'local' | 'server';
  /** 是否需要访问令牌（server 模式为 true）。 */
  authRequired?: boolean;
  /** 各项上限，界面文案（「单文件 ≤ 200 MB」）与前端预检都读这里。 */
  limits: {
    /** 单文件上限（MB），需求硬约束 200。 */
    maxFileMB: number;
    /** 同上，字节形式，用于前端比较 file.size。 */
    maxFileBytes: number;
    /** 达到此体积（MB）先弹「大文件提醒」确认框。 */
    largeFileMB: number;
    /** STL 三角面上限，超过直接拒绝（E_MESH_TOO_DENSE）。 */
    maxStlTriangles: number;
    /** 单次最多添加的文件数。 */
    maxBatchFiles: number;
    /** 压缩包内文件数上限。 */
    maxArchiveFiles: number;
    /** 文件保留小时数，界面多处显示「N 小时后自动清理」。 */
    retentionHours: number;
  };
  /** 全部受支持的输入扩展名（小写），用于文件选择器 accept 与错误提示。 */
  allowedExts: string[];
  /** 受支持的压缩包扩展名（zip / rar / 7z）。 */
  archiveExts: string[];
  /** 全部输入格式，顺序即默认展示顺序。 */
  formats: FormatInfo[];
  /** 全部输出格式，顺序即卡片顺序；第一个是默认。 */
  outputFormats: OutputFormatInfo[];
  /** 全部可选单位，顺序即下拉框顺序。 */
  units: UnitInfo[];
  /** 默认单位 Key（mm）。 */
  defaultUnit: string;
  /** 默认输出格式的描述（STP / STEP AP214）。 */
  output: { key?: string; ext: string; label: string; standard: string; schema: string; unit: string };
  /** 引擎状态卡片的数据。 */
  engines: EngineInfo[];
  /** 桥接引擎接入状态。 */
  bridge: BridgeInfo;
  /** 装配体拆分能力（Node 回退后端可能不提供）。 */
  split?: {
    maxFileMB: number;
    maxFileBytes: number;
    formats: string[];
  };
  /** 打印风险分析能力（Node 回退后端可能不提供）。 */
  printRisk?: {
    maxFileMB: number;
    maxFileBytes: number;
    formats: string[];
    thresholds: { highMM: number; mediumMM: number };
  };
  /** CNC 制造分析能力（仅 STEP / STP 单零件，不支持装配体）。 */
  cnc?: {
    maxFileMB: number;
    maxFileBytes: number;
    formats: string[];
    note?: string;
    thresholds?: Record<string, number>;
  };
}

/* ------------------------------------------------------------------ *
 *  装配体拆分（POST /api/split 等）
 * ------------------------------------------------------------------ */

/** 拆分结果中的一个零件文件（后端 engine.SplitPartInfo）。 */
export interface SplitPart {
  id: string;
  index: number;
  name: string;
  /** 下载时的展示文件名（含扩展名）。 */
  fileName: string;
  ext: string;
  size: number;
  /** STEP 零件的 B-Rep 面数（仅 stp）。 */
  faces?: number;
  /** STL 零件的三角面数（仅 stl）。 */
  triangles?: number;
  /** 包围盒（模型原始坐标，mm），旧任务记录可能缺省。 */
  bbox?: { min: [number, number, number]; max: [number, number, number] };
  /** 质心（模型原始坐标，mm）。 */
  centroid?: [number, number, number];
  /** 体积（mm³，STEP 由 BRepGProp 精确计算，网格为散度定理近似）。 */
  volume?: number;
  /** 表面积（mm²）。 */
  area?: number;
}

/** 一次装配体拆分任务的完整状态（后端 server.SplitJob）。 */
export interface SplitJob {
  id: string;
  fileId: string;
  sourceName: string;
  formatKey: FormatKey;
  formatLabel: string;
  size: number;
  status: 'queued' | 'splitting' | 'done' | 'error' | 'cancelled';
  progress: number | null;
  phase: string;
  stage: string;
  parts: SplitPart[];
  warnings?: string[];
  /** structure = STEP 按结构树；components = 网格按可拆解连通分量。 */
  splitMode?: 'structure' | 'components' | string;
  outputLabel?: string;
  totalTriangles?: number;
  /** 是否存在整体联动网格 assembly.bin（OSBPART1），用于装配体多零件画布。 */
  hasAssembly?: boolean;
  error?: JobError;
  createdAt: number;
  finishedAt?: number;
}

/* ------------------------------------------------------------------ *
 *  打印风险分析（POST /api/print-risk 等）
 * ------------------------------------------------------------------ */

export interface PrintRiskThresholds {
  highMM: number;
  mediumMM: number;
}

export interface PrintRiskBin {
  label: string;
  count: number;
}

export interface PrintRiskRegion {
  id: number;
  risk: 'high' | 'medium' | string;
  faces: number;
  minMM: number;
  avgMM: number;
  maxMM: number;
  areaMM2: number;
  center: [number, number, number];
}

export interface PrintRiskSummary {
  faces: number;
  vertices: number;
  droppedFaces: number;
  watertight: boolean;
  openEdges: number;
  nonManifoldEdges: number;
  measuredFaces: number;
  unmeasuredFaces: number;
  highFaces: number;
  mediumFaces: number;
  lowFaces: number;
  thinWallCount: number;
  minThicknessMM: number;
  avgThicknessMM: number;
  medianThicknessMM: number;
  maxThicknessMM: number;
  thinMinThicknessMM: number;
  thinAvgThicknessMM: number;
  sizeMM: [number, number, number];
  volumeMM3: number;
}

/** 薄壁区间设置中的单档壁厚区间与显示色值（key 为 high | medium | low）。 */
export interface PrintRiskThinBand {
  key: 'high' | 'medium' | 'low';
  label: string;
  minMM: number;
  maxMM: number; // 0 表示无上限（仅 low 档）
  color: string;
}

/** 用户可保存的薄壁区间设置。 */
export interface PrintRiskThinWallSettings {
  areaThresholdMM2: number;
  bands: PrintRiskThinBand[];
}

/** 薄壁检测结果汇总，数量单位均为 pcs（连通薄壁区域数）。 */
export interface PrintRiskThinWallResult {
  hasRisk: boolean;
  settings: PrintRiskThinWallSettings;
  bandCounts: Record<string, number>;
  thinWallCount: number;
  maxThicknessMM: number;
  minThicknessMM: number;
}

export interface PrintRiskResult {
  sourceFormat: string;
  thresholds: PrintRiskThresholds;
  summary: PrintRiskSummary;
  bins: PrintRiskBin[];
  regions: PrintRiskRegion[];
  thinWall?: PrintRiskThinWallResult;
  warnings?: string[];
}

export interface PrintRiskJob {
  id: string;
  fileId: string;
  sourceName: string;
  formatKey: FormatKey;
  formatLabel: string;
  size: number;
  status: 'queued' | 'analyzing' | 'done' | 'error' | 'cancelled';
  progress: number | null;
  phase: string;
  stage: string;
  result?: PrintRiskResult;
  error?: JobError;
  createdAt: number;
  finishedAt?: number;
}

export interface PrintRiskListItem {
  id: string;
  sourceName: string;
  formatLabel: string;
  size: number;
  status: string;
  thinWallCount: number;
  highFaces: number;
  mediumFaces: number;
  lowFaces: number;
  minThicknessMM: number;
  createdAt: number;
  finishedAt?: number;
}

/* ------------------------------------------------------------------ *
 *  CNC 制造分析（POST /api/cnc-analysis 等）
 * ------------------------------------------------------------------ */

export interface CNCThresholds {
  envelopeMediumMM: number;
  envelopeHighMM: number;
  minDimMediumMM: number;
  minDimHighMM: number;
  smallHoleMediumMM: number;
  smallHoleHighMM: number;
  deepRatioMedium: number;
  deepRatioHigh: number;
  edgeMarginMediumMM: number;
  edgeMarginHighMM: number;
  sharpMediumDeg: number;
  sharpHighDeg: number;
  filletHighMM: number;
  filletMediumMM: number;
  slotWidthHighMM: number;
  slotWidthMediumMM: number;
  deepSlotRatioMedium: number;
  deepSlotRatioHigh: number;
  thinWallHighMM: number;
  thinWallMediumMM: number;
  duplicateMinCount: number;
}

/** 一条加工风险问题：类别、级别、位置与修改建议（info 为不计扣分的提示性发现）。 */
export interface CNCIssue {
  id: number;
  category: string;
  categoryLabel: string;
  severity: 'high' | 'medium' | 'info' | string;
  title: string;
  detail: string;
  location: [number, number, number];
  suggestion: string;
}

export interface CNCCheckStat {
  key: string;
  label: string;
  issues: number;
  high: number;
  medium: number;
  info: number;
}

/** STEP 三角化生成的 STL 中间网格质量（「STL模型检测」依据）。 */
export interface CNCMeshStats {
  triangles: number;
  openEdges: number;
  nonManifoldEdges: number;
  inconsistentEdges: number;
  dropped: number;
  repairedFaces: number;
  closed: boolean;
}

export interface CNCSummary {
  brepFaces: number;
  brepEdges: number;
  solids: number;
  shells: number;
  faces: number;
  vertices: number;
  dimensions: [number, number, number];
  bboxMin: [number, number, number];
  bboxMax: [number, number, number];
  volumeMM3: number;
  holeCount: number;
  sharpCornerCount: number;
  throughSharpCount: number;
  blindSharpCount: number;
  filletCount: number;
  slotCount: number;
  threadCount: number;
  undercutCount: number;
  logoCount: number;
  internalVoidCount: number;
  duplicateGroups: number;
  highRiskCount: number;
  mediumRiskCount: number;
  infoCount: number;
  overallRisk: 'low' | 'medium' | 'high' | string;
  score: number;
  meshStats: CNCMeshStats;
  checks: CNCCheckStat[];
}

export interface CNCResult {
  sourceFormat: string;
  thresholds: CNCThresholds;
  summary: CNCSummary;
  issues: CNCIssue[];
  warnings?: string[];
}

export interface CNCJob {
  id: string;
  fileId: string;
  sourceName: string;
  formatKey: FormatKey;
  formatLabel: string;
  size: number;
  status: 'queued' | 'analyzing' | 'done' | 'error' | 'cancelled';
  progress: number | null;
  phase: string;
  stage: string;
  result?: CNCResult;
  error?: JobError;
  createdAt: number;
  finishedAt?: number;
}

export interface CNCListItem {
  id: string;
  sourceName: string;
  formatLabel: string;
  size: number;
  status: string;
  highRiskCount: number;
  mediumRiskCount: number;
  overallRisk: string;
  score: number;
  createdAt: number;
  finishedAt?: number;
}

/* ------------------------------------------------------------------ *
 *  上传与任务
 * ------------------------------------------------------------------ */

/**
 * 一个已上传、尚未转换的暂存文件（POST /api/files 的响应 file 字段）。
 * 刻意不含服务器本地路径——前端只需要 id 去创建任务。
 */
export interface FileRecord {
  /** 暂存文件 id，提交任务时用。 */
  id: string;
  /** 清洗后的展示文件名（去掉了路径部分与控制字符）。 */
  name: string;
  /** 小写扩展名（不含点）。 */
  ext: string;
  formatKey: FormatKey;
  formatLabel: string;
  /** 字节数（服务端实测，不是客户端声明）。 */
  size: number;
  /** 文件内容的 SHA-256（十六进制），供「输出指纹」比对。 */
  sha256: string;
  createdAt: number;
  /** 该格式是否需要桥接引擎（= !builtin）。 */
  needsBridge: boolean;
  /** 桥接引擎当前是否已配置。needsBridge && !bridgeConfigured 时前端停在「需授权桥接」不创建任务。 */
  bridgeConfigured: boolean;
  /** 处理该格式的引擎名。 */
  engine: string;
}

/**
 * 可展示给用户的任务错误（后端 server.JobError）。
 * 前端按 code 做分支，所以错误码一旦发布就不能改名。
 * 已知的分支点：E_FILE_NOT_FOUND → 重试时自动重新上传；E_BRIDGE_REQUIRED → 弹桥接指引。
 */
export interface JobError {
  /** 稳定的机器可读错误码（E_STL_FORMAT / E_MESH_TOO_DENSE / E_TIMEOUT …）。 */
  code: string;
  /** 一句话说明发生了什么，直接显示。 */
  message: string;
  /** 下一步建议，可为空。 */
  hint?: string;
  /** 相关说明文档路径（目前只有桥接错误带），前端据此给「查看接入指引」链接。 */
  docs?: string;
}

/** 源网格 / 模型的质量统计（result.sourceStats）。 */
export interface SourceStats {
  /** 'binary' / 'ascii'（STL）或 'iges' / 'step' / 'native-cad'。 */
  kind?: string;
  triangles?: number;
  vertices?: number;
  edges?: number;
  /** 因顶点重合而被丢弃的退化三角面数。 */
  degenerateDropped?: number;
  /** 只被一个面使用的边——网格在这里有洞。 */
  openEdges?: number;
  /** 被三个及以上面使用的边——T 形接缝等非流形情况。 */
  nonManifoldEdges?: number;
}

/** 输出 B-Rep 的结构统计（result.outputStats）。 */
export interface OutputStats {
  faces?: number;
  closed?: boolean;
  representation?: 'solid' | 'surface';
}

/**
 * STL→STEP 共面三角面合并统计（result.coplanar）。
 * 前端据此显示「共面合并 576 → 146 面」「省去 N 条片内边」。
 * enabled=false 表示合并被关闭（CX_COPLANAR_MERGE=0），其余字段仍有效但等于未合并的数值。
 */
export interface CoplanarStats {
  enabled: boolean;
  /** 焊点后的三角面总数。 */
  triangles: number;
  /** 合并后输出的 ADVANCED_FACE 数。 */
  faces: number;
  /** 成功合并的多三角面平面片数。 */
  patches: number;
  /** 被合并进平面片的三角面数。 */
  mergedTriangles: number;
  /** 省去的片内边数。 */
  removedEdges: number;
  /** 省去的片内顶点数。 */
  removedVertices: number;
}

/**
 * 任务成功后的结果摘要（result 字段）。字段随输入与输出格式不同而有所差异：
 * STL 输入有 coplanar 与完整的 sourceStats；IGES / STEP 输入只有 faces；
 * 网格类输出（STL / WRL / DXF）有 triangles；桥接输出 engine 是桥接引擎名。
 */
export interface JobResult {
  /** 引擎显示名（"OpenShapeBridge Mesh→B-Rep" / "OpenCascade (CGO 原生内核)" / 桥接引擎名）。 */
  engine: string;
  /** 引擎的详细说明。 */
  engineDetail?: string;
  /** 源格式标签。 */
  sourceFormat?: string;
  /** STL 源坐标单位（mm / cm / m / in）。 */
  sourceUnit?: string;
  /** 输出单位，固定 "mm"。 */
  outputUnit?: string;
  /** 实际应用的毫米换算系数。 */
  unitScale?: number;
  /** 'solid' 封闭实体 / 'surface' 曲面壳体。 */
  representation?: 'solid' | 'surface';
  closed?: boolean;
  /** 输出 B-Rep 面数（STP / IGES 输出）。 */
  faces?: number;
  /** 输出三角面数（网格类输出）。 */
  triangles?: number;
  outputFormat?: string;
  outputExt?: string;
  /** 输出文件字节数（磁盘实测）。 */
  bytes: number;
  /** 输出文件 SHA-256。 */
  sha256?: string;
  sourceStats?: SourceStats;
  outputStats?: OutputStats;
  coplanar?: CoplanarStats;
  /** 质量提示（「STL 存在 N 条开放边…」「网格类输出不保留参数化特征」），界面逐条展示。 */
  warnings?: string[];
}

/**
 * 任务状态。生命周期：
 *   queued → converting → done | error
 *   任意非终态 → cancelled（用户取消）
 *   重启后未完成的任务 → error（E_INTERRUPTED）
 */
export type JobStatus = 'queued' | 'converting' | 'done' | 'error' | 'cancelled';

/**
 * 一个转换任务（对应后端 server.Job 的公开视图）。
 * 来源有三：创建任务接口的同步响应、SSE 的 job 事件、GET /api/jobs 的全量列表。三者结构完全相同。
 */
export interface Job {
  id: string;
  /** 对应的暂存文件 id（成功后服务端会删掉暂存记录，但这里仍保留）。 */
  fileId: string;
  /** 源文件名。 */
  name: string;
  /** 源文件扩展名。 */
  ext: string;
  formatKey: FormatKey;
  formatLabel: string;
  /** 源文件大小。 */
  size: number;
  /** 源文件 SHA-256；重启后恢复的旧记录可能为 null。 */
  inputSha256: string | null;
  /** 实际输出格式（如 "STP"、"IGES"）。 */
  outputFormat?: string;
  /** 实际输出扩展名（如 "stp"）。前端用它显示「下载 STP」而不是硬编码。 */
  outputExt?: string;
  /** 浏览器保存时显示的文件名（源文件名主体 + 输出扩展名）。 */
  downloadName: string;
  status: JobStatus;
  /**
   * 0–100 的进度；null 表示该阶段不可度量（IGES / STEP / 桥接），前端显示不定进度条而不是假数字。
   * done 时恒为 100。
   */
  progress: number | null;
  /** STL 源坐标单位；非 STL 输入为 null。 */
  sourceUnit: string | null;
  unitScale: number;
  outputUnit: string;
  /** 阶段标识（upload / queued / starting / reading / writing / verifying / done / cancelled）。 */
  phase: string;
  /** 面向用户的阶段文案（「正在写入 STEP 曲面片」），直接显示在进度条旁。 */
  stage: string;
  /** 创建时间（毫秒时间戳）。 */
  createdAt: number;
  startedAt: number | null;
  finishedAt: number | null;
  /** 转换耗时（毫秒）。 */
  durationMs: number | null;
  /** 该任务是否涉及桥接（输入非 builtin 或输出 bridge-required）。 */
  needsBridge: boolean;
  /** status=done 且输出文件仍在。false 时下载按钮不显示。 */
  outputAvailable: boolean;
  /** 曾完成、但输出已被保留期清理。前端据此显示「已清理」并提示重新转换。 */
  outputExpired: boolean;
  /** 下载地址（/api/jobs/:id/download）；无输出时为 null。 */
  downloadUrl: string | null;
  result: JobResult | null;
  error: JobError | null;
}

/** 队列快照。SSE 的 hello / queue 事件与 GET /api/jobs 都会带。 */
export interface QueueState {
  /** 当前正在转换的任务 id；空闲时 null。 */
  activeId: string | null;
  /** 排队中的任务数。 */
  queued: number;
  /** 转换中的任务数（串行设计下只能是 0 或 1）。 */
  converting: number;
}

/* ------------------------------------------------------------------ *
 *  隐私与安全（GET /api/security/posture）
 * ------------------------------------------------------------------ */

/** 一条安全检查项。ok 恒为 true——它们描述的是已落实的机制。 */
export interface CheckItem {
  id: string;
  title: string;
  detail: string;
  ok: boolean;
}

/**
 * 认证状态登记（对应 compliance/certificate.json）。
 * 当前 status 为 'not_certified'，界面如实显示「待认证机构签发」，不展示虚构证书编号。
 * 取得真实证书后后端会填入 certificateNumber 等字段，界面自动切换展示。
 */
export interface CertificateInfo {
  /** 标准名（"ISO/IEC 27001 & ISO/IEC 27701"）。 */
  standard: string;
  /** 'certified' 已认证 / 'in_progress' 审核中 / 'not_certified' 未认证。 */
  status: 'certified' | 'in_progress' | 'not_certified';
  /** 状态的显示文案。 */
  statusLabel: string;
  /** 证书编号；未认证时 null。 */
  certificateNumber: string | null;
  /** 认证机构；未认证时 null。 */
  certificationBody: string | null;
  /** 有效期；未认证时 null。 */
  validUntil: string | null;
  /** 认证范围；未认证时 null。 */
  scope: string | null;
  certificateFile?: string | null;
  /** 声明文案，界面完整显示。 */
  statement: string;
}

/**
 * ISO 控制域与软件功能的对应项。
 * implemented=false 的条目是组织治理类材料（风险评估、内部审核等）——软件做不到，如实标注。
 */
export interface ControlItem {
  /** 控制域编号（"A.5 / 数据最小化"）。 */
  id: string;
  title: string;
  detail: string;
  implemented: boolean;
}

/** 本地数据占用统计，隐私页显示「上传 N 个 / 输出 N 个 / 临时 N 个 / 历史 N 条」。 */
export interface LocalDataSummary {
  uploads: { files: number; bytes: number };
  outputs: { files: number; bytes: number };
  temp: { files: number; bytes: number };
  historyRecords: number;
}

/** 隐私页的完整数据（GET /api/security/posture 的 posture 字段）。 */
export interface Posture {
  /** 快照生成时间（RFC 3339）。 */
  generatedAt: string;
  app: { name: string; version: string };
  /** 运行时事实：绑定地址、端口、各安全机制是否开启。 */
  runtime: {
    bindAddress: string;
    port: number;
    hostGuard: boolean;
    csp: boolean;
    telemetry: boolean;
    externalAssets: boolean;
    builtinEngineNetworkAccess: boolean;
    /** 边界说明：桥接引擎的行为由接入方负责。 */
    note: string;
  };
  /** 策略上限的数值，与 capabilities.limits 对应。 */
  policy: {
    maxFileMB: number;
    largeFileMB: number;
    retentionHours: number;
    maxStlTriangles: number;
    maxBatchFiles: number;
    deleteInputOnSuccess: boolean;
  };
  checks: CheckItem[];
  certificate: CertificateInfo;
  controls: ControlItem[];
  data: LocalDataSummary;
}

/* ------------------------------------------------------------------ *
 *  实时事件（GET /api/events）
 * ------------------------------------------------------------------ */

/**
 * SSE 事件流推送的事件。每条事件的 JSON 都有 type 字段，AppContext 据此分发：
 *   hello  连接建立时服务端主动推的第一条，带队列快照
 *   job    单个任务的状态更新，按 id 合并进本地列表
 *   queue  队列快照变化
 *   reset  服务端执行了「彻底清除」，本地列表全部清空
 */
export type JobEvent =
  | { type: 'hello'; queue: QueueState; serverTime: number }
  | { type: 'job'; job: Job }
  | { type: 'queue'; activeId: string | null; queued: number; converting: number }
  | { type: 'reset' };

/* ------------------------------------------------------------------ *
 *  界面状态
 * ------------------------------------------------------------------ */

export type ToastTone = 'success' | 'error' | 'info';

/** 右下角通知。notify() 创建，5.2 秒后自动消失，最多同时显示 4 条。 */
export interface ToastMessage {
  id: string;
  tone: ToastTone;
  title: string;
  description?: string;
}

/**
 * 模型格式转换列表里的一行（包含尚未上传成功的本地文件）。
 *
 * 这是前端独有的结构，后端不认识它。一行有两种状态来源（见 Workbench 的 resolveView）：
 *   1. 本地状态：uploading / 上传失败的 error —— 还没有 jobId，用本对象自己的字段。
 *   2. 服务端状态：一旦有 jobId，status / progress / stage / result / error 等都以 Job 为准。
 *
 * status 的取值比 JobStatus 多两个：'uploading'（正在上传）与 'ready'（已上传、未入队，如等待桥接）。
 */
export interface WorkbenchItem {
  /** 前端生成的行 id（w1、w2…），与服务端无关，用作 React key 与 patchItem 的定位。 */
  key: string;
  /**
   * 源文件对象。正常情况下就是用户选的那个 File；
   * 从压缩包解出的条目这里存的是压缩包本身（浏览器拿不到解出来的 File），所以预览与重传对它们不可用。
   */
  file: File;
  /** 服务端文件 id；上传成功后才有。 */
  id?: string;
  name: string;
  size: number;
  ext: string;
  formatKey: FormatKey;
  formatLabel: string;
  status: 'uploading' | 'ready' | 'queued' | 'converting' | 'done' | 'error' | 'cancelled';
  progress: number | null;
  phase: string;
  stage: string;
  sha256?: string;
  outputFormat?: string;
  outputExt?: string;
  /** 服务端任务 id；创建任务后才有。有它之后状态以服务端 Job 为准。 */
  jobId?: string;
  needsBridge?: boolean;
  bridgeConfigured?: boolean;
  /** 浏览器端预估的二进制 STL 面数（只读文件头），上传前拦截超密网格用。 */
  localTriangles?: number;
  result?: JobResult | null;
  error?: JobError | null;
  downloadUrl?: string | null;
  durationMs?: number | null;
  /** 创建任务接口返回的快照：SSE 推送到达前先用它渲染，避免状态短暂回退。 */
  snapshot?: Job | null;
}

/**
 * 在添加阶段就被本机校验拦截的文件（格式 / 空文件 / 超限 / 重复 / 超数 / 超密 / 压缩包问题）。
 * 这些文件一个字节都没发给服务端，显示在「未加入队列」面板。
 * code 的取值与后端错误码对齐，便于将来统一处理。
 */
export interface RejectedFile {
  key: string;
  name: string;
  size: number;
  /** 面向用户的原因说明。 */
  reason: string;
  code:
    | 'E_FILE_TOO_LARGE'
    | 'E_UNSUPPORTED_FORMAT'
    | 'E_EMPTY_FILE'
    | 'E_TOO_MANY_FILES'
    | 'E_DUPLICATE'
    | 'E_MESH_TOO_DENSE'
    | 'E_ARCHIVE_ENCRYPTED'
    | 'E_ARCHIVE_NESTED'
    | 'E_ARCHIVE_CORRUPTED'
    | 'E_ARCHIVE_TOO_MANY_FILES'
    | 'E_ARCHIVE_UNSAFE_PATH';
}

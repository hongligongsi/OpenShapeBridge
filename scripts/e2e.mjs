/**
 * 端到端验收脚本：启动独立数据目录的生产服务，用真实 Chrome/Edge 走完
 * 上传 → 转换 → 预览 → 下载（含 ZIP）→ 校验拦截 → 桥接指引 → 记录 → 隐私页 → 彻底清除，
 * 并在 screenshots/ 下输出关键界面截图供人工复核。
 *
 * 用法：npm run e2e            （默认使用 5199 端口与临时数据目录）
 */
import { spawn } from 'node:child_process';
import { createRequire } from 'node:module';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { zipSync, strToU8 } from 'fflate';

const require = createRequire(import.meta.url);
const { chromium } = require('playwright-core');

const ROOT = fileURLToPath(new URL('..', import.meta.url));
const PORT = Number(process.env.E2E_PORT || 5199);
const BASE = `http://127.0.0.1:${PORT}`;
const SHOTS = path.join(ROOT, 'screenshots');
const DOWNLOADS = path.join(ROOT, '.tmp-e2e-downloads');

const BROWSERS = [
  process.env.E2E_BROWSER,
  'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe',
  'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe',
  'C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe',
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/google-chrome',
  '/usr/bin/chromium',
].filter(Boolean);

function findBrowser() {
  for (const candidate of BROWSERS) {
    if (fs.existsSync(candidate)) return candidate;
  }
  throw new Error('找不到 Chrome 或 Edge，请设置 E2E_BROWSER 指向可执行文件。');
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** 截图前收起右下角通知，避免固定定位的浮层遮挡整页截图内容。 */
async function dismissToasts(page) {
  const closers = page.locator('.toast__close');
  for (let i = 0; i < 8; i++) {
    if ((await closers.count()) === 0) break;
    try {
      await closers.first().click({ timeout: 800 });
    } catch {
      break;
    }
    await sleep(120);
  }
  await sleep(220);
}

/** 生成一个超过 20 MB 的 ASCII STL，用于验证“大文件确认”弹窗（不会真正转换）。 */
function makeLargeAsciiStl(targetBytes) {
  const facet = 'facet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\n';
  const perSolid = `solid big\n${facet.repeat(1000)}endsolid big\n`;
  const solids = Math.ceil(targetBytes / Buffer.byteLength(perSolid));
  return Buffer.from(`solid big\n${facet.repeat(solids * 1000)}endsolid big\n`);
}

async function waitForHealth(timeoutMs = 15000) {
  const started = Date.now();
  while (Date.now() - started < timeoutMs) {
    try {
      const res = await fetch(`${BASE}/api/health`);
      if (res.ok) return;
    } catch { /* 服务尚未就绪 */ }
    await sleep(150);
  }
  throw new Error('本机服务在 15 秒内未就绪');
}

const results = [];
const record = (name, ok, detail = '') => {
  results.push({ name, ok, detail });
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${detail ? ` — ${detail}` : ''}`);
};

async function main() {
  fs.mkdirSync(SHOTS, { recursive: true });
  fs.rmSync(DOWNLOADS, { recursive: true, force: true });
  fs.mkdirSync(DOWNLOADS, { recursive: true });

  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'cx-e2e-data-'));
  const bigStlPath = path.join(os.tmpdir(), `cx-e2e-large-${Date.now()}.stl`);

  // 默认优先使用 Go 单二进制（go-backend/dist/OpenShapeBridge.exe）；E2E_SERVER=node 可切回旧版对照
  const goBin = path.join(ROOT, 'go-backend', 'dist', 'OpenShapeBridge.exe');
  const useGo = process.env.E2E_SERVER !== 'node' && fs.existsSync(goBin);
  const serverEnv = { ...process.env, PORT: String(PORT), CX_DATA_DIR: dataDir, CX_OPEN: '0' };
  const server = useGo
    ? spawn(goBin, [], { cwd: ROOT, env: serverEnv, stdio: ['ignore', 'pipe', 'pipe'] })
    : spawn(process.execPath, ['server/index.mjs'], { cwd: ROOT, env: serverEnv, stdio: ['ignore', 'pipe', 'pipe'] });
  let serverLog = '';
  server.stdout.on('data', (chunk) => { serverLog += chunk.toString(); });
  server.stderr.on('data', (chunk) => { serverLog += chunk.toString(); });

  let browser;
  try {
    await waitForHealth();
    record('服务启动', true, `${BASE}，数据目录 ${dataDir}，服务端：${useGo ? 'Go 单二进制' : 'Node 版'}`);

    const executablePath = findBrowser();
    browser = await chromium.launch({ executablePath, headless: true, args: ['--hide-scrollbars'] });
    const context = await browser.newContext({
      viewport: { width: 1440, height: 960 },
      deviceScaleFactor: 1,
      acceptDownloads: true,
      locale: 'zh-CN',
    });
    const page = await context.newPage();
    const consoleErrors = [];
    page.on('console', (msg) => { if (msg.type() === 'error') consoleErrors.push(msg.text()); });
    page.on('pageerror', (error) => consoleErrors.push(`pageerror: ${error.message}`));

    /* 1. 模型格式转换首屏 */
    await page.goto(BASE, { waitUntil: 'domcontentloaded' });
    await page.waitForSelector('.dropzone');
    await page.waitForSelector('.sidebar__trust-meta .live-dot.is-on', { timeout: 8000 });
    const heroTitle = await page.locator('.hero__title').innerText();
    record('模型格式转换首屏渲染', heroTitle.includes('把三维模型') && heroTitle.includes('格式'), heroTitle.replace(/\s+/g, ' '));
    const unitOptions = await page.locator('[data-testid=unit-select] option').allTextContents();
    const unitNote = await page.locator('.setup-strip__note').innerText();
    record('单位策略：默认毫米且可选源单位', unitOptions.length === 4 && unitOptions[0].includes('毫米') && /输出统一为 mm/.test(unitNote), unitOptions.join(' / '));

    /* 输出格式选择区：9 种卡片全部可选，选中态与桥接提示如实联动 */
    const formatCards = page.locator('.of-card');
    const cardCount = await formatCards.count();
    await page.locator('[data-testid="output-format-IGES"]').click();
    const igesSelected = await page.locator('[data-testid="output-format-IGES"]').getAttribute('aria-checked');
    await page.locator('[data-testid="output-format-3DM"]').click();
    const bridgeNote = await page.locator('.output-picker__note').innerText();
    await page.locator('[data-testid="output-format-STP"]').click();
    record('输出格式选择区：9 种卡片可选且桥接提示准确',
      cardCount === 9 && igesSelected === 'true' && /3DM/.test(bridgeNote) && /桥接引擎/.test(bridgeNote),
      `${cardCount} 种格式，选中 IGES 后切到 3DM 提示桥接`);
    const dropzoneHint = await page.locator('.dropzone__hint').innerText();
    record('上传前网格型 STEP 告知', /网格型 STEP/.test(dropzoneHint) && /不会恢复原始参数化/.test(dropzoneHint), '');
    await sleep(500); // 等待首屏入场动画结束再截图
    await page.screenshot({ path: path.join(SHOTS, '01-workbench.png'), fullPage: true });

    await page.getByRole('button', { name: /适用模型与保真度说明/ }).click();
    await page.waitForSelector('.modal .guide', { timeout: 8000 });
    const guideText = await page.locator('.modal .guide').innerText();
    record('适用模型与限制说明弹窗', /较适合的模型/.test(guideText) && /需要谨慎检查的模型/.test(guideText), '');
    await page.screenshot({ path: path.join(SHOTS, '14-model-guide.png') });
    await page.getByRole('button', { name: '我已了解' }).click();
    await page.waitForSelector('.modal .guide', { state: 'detached' });

    /* 2. STL 示例：上传 → 自动转换 → 完成 */
    await page.getByRole('button', { name: /试试：直齿轮 STL/ }).click();
    await page.waitForSelector('.file-row--done', { timeout: 45000 });
    const stlRow = page.locator('.file-row--done').first();
    const stlText = await stlRow.innerText();
    record('STL 转换完成', /封闭实体/.test(stlText), stlText.replace(/\s+/g, ' ').slice(0, 120));
    record('共面三角形合并生效', /共面合并 576 → 146 面/.test(stlText), stlText.replace(/\s+/g, ' ').slice(0, 160));
    record('结果行提供输出位置入口', (await stlRow.getByRole('button', { name: '输出位置' }).count()) === 1, '');
    await page.screenshot({ path: path.join(SHOTS, '02-stl-done.png'), fullPage: true });

    /* 3. 预览弹层（Three.js 本地渲染） */
    await stlRow.getByRole('button', { name: '预览' }).click();
    await page.waitForSelector('.preview-modal', { timeout: 15000 });
    await page.waitForSelector('.viewer-hint', { timeout: 20000 });
    await page.waitForSelector('.viewer-canvas canvas');
    await sleep(1400);
    const canvasBox = await page.locator('.viewer-canvas canvas').boundingBox();
    record('STL 三维预览', !!canvasBox && canvasBox.width > 200 && canvasBox.height > 200, `${Math.round(canvasBox?.width || 0)}×${Math.round(canvasBox?.height || 0)}`);
    await page.screenshot({ path: path.join(SHOTS, '03-preview.png') });
    await page.getByRole('button', { name: '关闭', exact: true }).click();
    await page.waitForSelector('.preview-modal', { state: 'detached' });

    /* 4. 下载 STP 并检查文件头 */
    const [stpDownload] = await Promise.all([
      page.waitForEvent('download', { timeout: 15000 }),
      stlRow.getByRole('button', { name: '下载 STP' }).click(),
    ]);
    const stpPath = path.join(DOWNLOADS, stpDownload.suggestedFilename());
    await stpDownload.saveAs(stpPath);
    const stpHead = fs.readFileSync(stpPath).subarray(0, 400).toString('utf8');
    const stpStat = fs.statSync(stpPath);
    record('下载 STEP 文件', stpHead.includes('ISO-10303-21') && /\.stp$/i.test(stpPath) && stpStat.size > 2000, `${stpDownload.suggestedFilename()} · ${stpStat.size} 字节`);

    /* 5. IGES 示例：OpenCascade 内核转换 */
    await page.getByRole('button', { name: /试试：安装块 IGES/ }).click();
    // 严格 CSP 禁止页面内 eval，因此全部用定位器等待而不是 waitForFunction。
    await page.locator('.file-row--done').nth(1).waitFor({ state: 'visible', timeout: 60000 });
    const igesRow = page.locator('.file-row--done').nth(1);
    const igesText = await igesRow.innerText();
    record('IGES 转换完成', /曲面壳体|封闭实体/.test(igesText), igesText.replace(/\s+/g, ' ').slice(0, 120));
    await page.screenshot({ path: path.join(SHOTS, '04-iges-done.png'), fullPage: true });

    /* 6. 打包下载 ZIP */
    const [zipDownload] = await Promise.all([
      page.waitForEvent('download', { timeout: 15000 }),
      page.getByRole('button', { name: /打包下载 ZIP/ }).click(),
    ]);
    const zipPath = path.join(DOWNLOADS, zipDownload.suggestedFilename());
    await zipDownload.saveAs(zipPath);
    const zipHead = fs.readFileSync(zipPath).subarray(0, 4).toString('latin1');
    record('ZIP 打包下载', zipHead.startsWith('PK') && fs.statSync(zipPath).size > 2000, `${zipDownload.suggestedFilename()} · ${fs.statSync(zipPath).size} 字节`);

    /* 6b. 压缩包导入 ZIP：有效 STL 入队转换，包内无关文件单独拒绝 */
    const sampleStl = fs.readFileSync(path.join(ROOT, 'public', 'samples', 'spur_gear.stl'));
    const bundle = zipSync({
      'models/gear_from_zip.stl': new Uint8Array(sampleStl),
      'notes/readme.txt': strToU8('not a cad file'),
    });
    await page.setInputFiles('[data-testid=file-input]', {
      name: 'bundle.zip',
      mimeType: 'application/zip',
      buffer: Buffer.from(bundle),
    });
    await page.locator('.file-row--done:has-text("gear_from_zip.stl")').waitFor({ state: 'visible', timeout: 45000 });
    const zipRejected = await page.locator('[data-testid=rejected-list]').innerText();
    record('ZIP 压缩包导入与逐项校验', /不支持 \.txt 格式/.test(zipRejected), 'gear_from_zip.stl 已转换，readme.txt 被拒绝');

    /* 7. 本机校验：>200 MB 的 STL 与不支持的格式 */
    await page.getByRole('button', { name: '清除提示' }).click();
    // 用稀疏文件构造 201 MB 占位（只校验大小，前端会在预检阶段拦截，不读取内容）。
    const bigFd = fs.openSync(bigStlPath, 'w');
    try { fs.ftruncateSync(bigFd, 201 * 1024 * 1024); } finally { fs.closeSync(bigFd); }
    await page.setInputFiles('[data-testid=file-input]', bigStlPath);
    await page.waitForSelector('.rejected-row', { timeout: 10000 });
    const rejectedText = await page.locator('[data-testid=rejected-list]').innerText();
    record('超 200 MB STL 被本机拦截', /超过单文件 200 MB 上限/.test(rejectedText), rejectedText.replace(/\s+/g, ' ').slice(0, 140));

    await page.setInputFiles('[data-testid=file-input]', {
      name: '装配说明.txt',
      mimeType: 'text/plain',
      buffer: Buffer.from('not a cad file'),
    });
    await page.locator('.rejected-row').nth(1).waitFor({ state: 'visible', timeout: 8000 });
    const rejectedText2 = await page.locator('[data-testid=rejected-list]').innerText();
    record('不支持的格式被本机拦截', /不支持 \.txt 格式/.test(rejectedText2), '');
    await dismissToasts(page);
    await page.screenshot({ path: path.join(SHOTS, '05-rejected.png'), fullPage: true });

    /* 8. 超过 20 MB 的合法 STL 触发“大文件确认” */
    fs.writeFileSync(bigStlPath, makeLargeAsciiStl(20.6 * 1024 * 1024));
    const bigSize = fs.statSync(bigStlPath).size;
    await page.setInputFiles('[data-testid=file-input]', bigStlPath);
    await page.waitForSelector('.modal .large-body', { timeout: 10000 });
    await sleep(480);
    const largeTitle = await page.locator('.modal__title').innerText();
    record('大文件（≥20 MB）转换前确认', /需要更长时间/.test(largeTitle), `文件 ${(bigSize / 1024 / 1024).toFixed(1)} MB`);
    await page.screenshot({ path: path.join(SHOTS, '06-large-confirm.png') });
    await page.getByRole('button', { name: /仅转换较小的|取消/ }).click();
    await page.waitForSelector('.modal .large-body', { state: 'detached' });

    /* 9. 原生格式 X_T：上传后显示需要桥接 */
    await page.setInputFiles('[data-testid=file-input]', {
      name: 'bracket.x_t',
      mimeType: 'application/octet-stream',
      buffer: Buffer.from('PARASOLID-PLACEHOLDER-CONTENT'),
    });
    await page.waitForSelector('.file-row--ready', { timeout: 15000 });
    const bridgeRow = page.locator('.file-row--ready').first();
    const bridgeText = await bridgeRow.innerText();
    record('X_T 提示需要桥接引擎', /需授权桥接|需桥接/.test(bridgeText), bridgeText.replace(/\s+/g, ' ').slice(0, 120));
    await dismissToasts(page);
    await page.screenshot({ path: path.join(SHOTS, '07-bridge-required.png'), fullPage: true });

    await bridgeRow.getByRole('button', { name: '桥接指引' }).click();
    await page.waitForSelector('.guide', { timeout: 8000 });
    await sleep(520);
    await page.screenshot({ path: path.join(SHOTS, '08-bridge-guide.png') });
    await page.getByRole('button', { name: '知道了' }).click();
    await page.waitForSelector('.guide', { state: 'detached' });

    /* 9b. 结果页「继续转换」：清理当前页面的临时选择状态，回到选择区 */
    await page.getByTestId('continue-convert').click();
    await page.locator('[data-testid=file-row]').first().waitFor({ state: 'detached', timeout: 8000 });
    const remainingRows = await page.locator('[data-testid=file-row]').count();
    record('继续转换清理当前选择状态', remainingRows === 0 && (await page.locator('.dropzone').isVisible()), `剩余 ${remainingRows} 条`);

    /* 10. 任务工作记录页 */
    await page.getByRole('link', { name: '任务工作记录' }).click();
    await page.waitForSelector('[data-testid=history-row]', { timeout: 10000 });
    const historyCount = await page.locator('[data-testid=history-row]').count();
    record('任务工作记录页', historyCount >= 2, `${historyCount} 条记录`);
    await sleep(300);
    await page.screenshot({ path: path.join(SHOTS, '09-history.png'), fullPage: true });

    /* 11. 隐私与安全页：认证状态必须如实显示为未认证 */
    await page.getByRole('link', { name: '隐私与安全' }).click();
    await page.waitForSelector('[data-testid=cert-card]', { timeout: 10000 });
    const certText = await page.locator('[data-testid=cert-card]').innerText();
    const certOk = /待认证机构签发/.test(certText) && /尚未签发/.test(certText);
    record('认证状态如实展示（未伪造证书）', certOk, certText.replace(/\s+/g, ' ').slice(0, 110));
    const dataText = await page.locator('[data-testid=data-card]').innerText();
    record('本机数据概览', /上传暂存/.test(dataText), dataText.replace(/\s+/g, ' ').slice(0, 110));
    await page.screenshot({ path: path.join(SHOTS, '10-privacy.png'), fullPage: true });

    /* 12. 彻底清除 */
    await page.getByRole('button', { name: '彻底清除本机数据' }).click();
    await page.waitForSelector('.confirm-body', { timeout: 8000 });
    await sleep(480);
    await page.screenshot({ path: path.join(SHOTS, '11-clear-confirm.png') });
    await page.getByRole('button', { name: '清除全部数据' }).click();
    await page.waitForSelector('.toast--success', { timeout: 15000 });
    await page.waitForSelector('[data-testid=data-card]:has-text("0 条")', { timeout: 10000 });
    const dataAfter = (await page.locator('[data-testid=data-card]').innerText()).replace(/\s+/g, ' ');
    record('彻底清除本机数据', /0 个/.test(dataAfter) && /0 条/.test(dataAfter), dataAfter.slice(0, 120));
    await page.screenshot({ path: path.join(SHOTS, '12-cleared.png'), fullPage: true });

    await page.getByRole('link', { name: '任务工作记录' }).click();
    await page.waitForSelector('.empty-state', { timeout: 10000 });
    record('清除后记录为空', true, '记录页显示空状态');

    /* 13. 查看器：3D 直读、2D 图纸渲染与 200 MB 拦截 */
    await page.getByRole('link', { name: '模型查看器' }).click();
    await page.waitForSelector('[data-testid=viewer-dropzone]', { timeout: 10000 });
    await dismissToasts(page);
    const viewerMeta = await page.locator('[data-testid=viewer-dropzone]').innerText();
    record('查看器首屏渲染与格式清单', /不超过 200 MB/.test(viewerMeta) && /≤ 50 个/.test(viewerMeta) && /OBJ \/ 3MF/.test(viewerMeta), viewerMeta.replace(/\s+/g, ' ').slice(0, 160));

    // 浏览器直读 STL：不落盘、不经服务端转换，Canvas 中应出现 576 个三角面。
    await page.setInputFiles('[data-testid=viewer-file-input]', path.join(ROOT, 'public', 'samples', 'spur_gear.stl'));
    await page.waitForSelector('.viewer-canvas canvas', { timeout: 20000 });
    await page.waitForSelector('.viewer-hint', { timeout: 20000 });
    await sleep(400);
    const measures3d = await page.locator('.viewer-measures').innerText();
    record('查看器 3D STL 直读渲染', /576 三角面/.test(measures3d) && /尺寸/.test(measures3d), measures3d.replace(/\s+/g, ' ').slice(0, 140));
    await page.screenshot({ path: path.join(SHOTS, '15-viewer-3d.png'), fullPage: true });

    // 轻量 DXF 图纸：自动切到 2D 模式，统计图元与图层。
    const dxfSample = [
      '0', 'SECTION', '2', 'ENTITIES',
      '0', 'LINE', '8', 'OUTLINE', '10', '0', '20', '0', '30', '0', '11', '100', '21', '40', '31', '0',
      '0', 'CIRCLE', '8', 'OUTLINE', '10', '50', '20', '20', '30', '0', '40', '15',
      '0', 'LINE', '8', 'DIM', '10', '0', '20', '-10', '30', '0', '11', '100', '21', '-10', '31', '0',
      '0', 'ENDSEC', '0', 'EOF', '',
    ].join('\n');
    await page.setInputFiles('[data-testid=viewer-file-input]', {
      name: 'sample.dxf', mimeType: 'application/dxf', buffer: Buffer.from(dxfSample),
    });
    await page.locator('.viewer-file:has-text("sample.dxf") .viewer-file__pick').waitFor({ state: 'visible', timeout: 10000 });
    await page.locator('.viewer-file:has-text("sample.dxf") .viewer-file__pick').click();
    await page.waitForSelector('.viewer-canvas--2d', { timeout: 15000 });
    await page.waitForSelector('.viewer-hint:has-text("拖拽平移")', { timeout: 15000 });
    const measures2d = await page.locator('.viewer-measures').innerText();
    record('查看器 2D DXF 图纸渲染', /3 图元/.test(measures2d) && /3 图层/.test(measures2d), measures2d.replace(/\s+/g, ' ').slice(0, 140));
    await page.screenshot({ path: path.join(SHOTS, '16-viewer-2d.png'), fullPage: true });

    // 查看器同样执行 200 MB 上限与格式白名单校验。
    const viewerBigFd = fs.openSync(bigStlPath, 'w');
    try { fs.ftruncateSync(viewerBigFd, 201 * 1024 * 1024); } finally { fs.closeSync(viewerBigFd); }
    await page.setInputFiles('[data-testid=viewer-file-input]', bigStlPath);
    await page.waitForSelector('.viewer-rejected li', { timeout: 10000 });
    const viewerRejected = await page.locator('.viewer-rejected').innerText();
    record('查看器超 200 MB 被本机拦截', /超过单文件 200 MB 上限/.test(viewerRejected), viewerRejected.replace(/\s+/g, ' ').slice(0, 140));

    /* 14. 窄屏（390px）无横向溢出 */
    const mobile = await context.newPage();
    await mobile.setViewportSize({ width: 390, height: 844 });
    await mobile.goto(BASE, { waitUntil: 'domcontentloaded' });
    await mobile.waitForSelector('.dropzone');
    const overflow = await mobile.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    record('窄屏布局无横向溢出', overflow <= 1, `scrollWidth - innerWidth = ${overflow}`);
    await mobile.screenshot({ path: path.join(SHOTS, '13-mobile.png'), fullPage: true });
    await mobile.close();

    if (consoleErrors.length > 0) {
      record('浏览器控制台无错误', false, consoleErrors.slice(0, 4).join(' | '));
    } else {
      record('浏览器控制台无错误', true, '');
    }
  } catch (error) {
    record('E2E 执行异常', false, error?.stack || String(error));
  } finally {
    try { await browser?.close(); } catch { /* ignore */ }
    server.kill();
    await sleep(300);
    fs.rmSync(dataDir, { recursive: true, force: true });
    fs.rmSync(bigStlPath, { force: true });
    fs.rmSync(DOWNLOADS, { recursive: true, force: true });
  }

  const failed = results.filter((item) => !item.ok);
  console.log(`\n==== E2E 汇总：${results.length - failed.length}/${results.length} 通过 ====`);
  if (failed.length > 0) {
    if (serverLog) console.log('--- 服务端日志 ---\n' + serverLog.slice(-2000));
    process.exitCode = 1;
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});

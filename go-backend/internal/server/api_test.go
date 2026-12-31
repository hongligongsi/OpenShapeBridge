// Go 版 HTTP 接口回归测试：覆盖上传限额、STL/IGES 转换、桥接姿态、单位换算、
// 取消任务、压缩包导入与彻底清除，行为对齐 Node 版 tests/api.test.mjs。
//
// 说明：转换在子进程执行，测试通过 CX_WORKER_BIN 指向编译好的 dist/OpenShapeBridge.exe，
// 因此运行前需先执行构建脚本（见 scripts/build-go.ps1）。
package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"openshapebridge/internal/config"
)

var (
	testBase   string
	testData   string
	testServer *httptest.Server
)

// workspaceRoot 定位仓库根目录：测试工作目录为 go-backend/internal/server。
func workspaceRoot() string {
	abs, _ := filepath.Abs(filepath.Join("..", "..", ".."))
	return abs
}

func TestMain(m *testing.M) {
	root := workspaceRoot()
	exe := filepath.Join(root, "go-backend", "dist", "OpenShapeBridge.exe")
	if _, err := os.Stat(exe); err != nil {
		fmt.Println("跳过 API 测试：未找到 dist/OpenShapeBridge.exe，请先运行 scripts/build-go.ps1")
		os.Exit(0)
	}
	_ = os.Setenv("CX_WORKER_BIN", exe)
	_ = os.Unsetenv("CX_BRIDGE_CMD")
	_ = os.Unsetenv("CX_CROSSMANAGER_CMD")

	tmp, err := os.MkdirTemp("", "cx-go-api-")
	if err != nil {
		panic(err)
	}
	testData = filepath.Join(tmp, "data")
	app, err := NewApp(testData)
	if err != nil {
		panic(err)
	}
	testServer = httptest.NewServer(app.Handler())
	testBase = testServer.URL
	code := m.Run()
	app.Manager.Shutdown()
	testServer.Close()
	_ = os.RemoveAll(tmp)
	os.Exit(code)
}

/* ----------------------------- 测试辅助 ----------------------------- */

func uploadBytes(t *testing.T, name string, body []byte) (*http.Response, map[string]any) {
	t.Helper()
	res, err := http.Post(testBase+"/api/files?name="+urlQuery(name), "application/octet-stream", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("upload %s: %v", name, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return res, out
}

func urlQuery(s string) string { return url.QueryEscape(s) }

func doJSON(t *testing.T, method, path string, payload any) (*http.Response, map[string]any) {
	t.Helper()
	var rd io.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, testBase+path, rd)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return res, out
}

// waitJob 轮询任务直到 done / error / cancelled。
func waitJob(t *testing.T, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		_, body := doJSON(t, "GET", "/api/jobs/"+id, nil)
		job, _ := body["job"].(map[string]any)
		if job != nil {
			switch job["status"] {
			case "done", "error", "cancelled":
				return job
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("任务 %s 超时，最后状态：%v", id, job)
		}
		time.Sleep(120 * time.Millisecond)
	}
}

func convertAndWait(t *testing.T, fileID, unit string) map[string]any {
	t.Helper()
	payload := map[string]any{"fileIds": []string{fileID}}
	if unit != "" {
		payload["unit"] = unit
	}
	res, body := doJSON(t, "POST", "/api/convert", payload)
	if res.StatusCode != 202 {
		t.Fatalf("创建任务失败 status=%d body=%v", res.StatusCode, body)
	}
	jobs, _ := body["jobs"].([]any)
	first, _ := jobs[0].(map[string]any)
	return waitJob(t, first["id"].(string))
}

func getText(t *testing.T, path string) string {
	t.Helper()
	res, err := http.Get(testBase + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func subMap(m map[string]any, key string) map[string]any {
	v, _ := m[key].(map[string]any)
	return v
}

func subList(m map[string]any, key string) []any {
	v, _ := m[key].([]any)
	return v
}

/* ----------------------------- 用例 ----------------------------- */

func TestHealthAndSecurityHeaders(t *testing.T) {
	res, err := http.Get(testBase + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("health status=%d", res.StatusCode)
	}
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "connect-src 'self'") {
		t.Fatalf("CSP 不符合预期：%s", csp)
	}
	if res.Header.Get("X-Content-Type-Options") != "nosniff" || res.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatal("缺少安全响应头")
	}

	_, caps := doJSON(t, "GET", "/api/capabilities", nil)
	limits := subMap(caps, "limits")
	if limits["maxFileMB"].(float64) != 200 || limits["maxFileBytes"].(float64) != 200*1024*1024 {
		t.Fatalf("体积上限异常：%v", limits)
	}
	if subMap(caps, "output")["ext"] != "stp" {
		t.Fatal("输出扩展名应为 stp")
	}
	wantKeys := []string{"STEP", "STL", "OBJ", "3MF", "PLY", "GLB", "IGES", "X_T", "JT", "SAT", "3DM", "GLTF", "PRT", "SLDPRT", "SLDASM", "IFC", "DWG", "DXF"}
	formats := subList(caps, "formats")
	if len(formats) != len(wantKeys) {
		t.Fatalf("格式数量=%d", len(formats))
	}
	for i, k := range wantKeys {
		if formats[i].(map[string]any)["key"] != k {
			t.Fatalf("格式顺序不符：第 %d 项=%v 期望 %s", i, formats[i], k)
		}
	}
	engines := subList(caps, "engines")
	// 9 行引擎：STL / IGES / STEP / 3DM / 网格 / IFC / DXF / DWG / 原生 CAD 桥接。
	// 前 8 行为内置或查看链路，须全部 ready（DWG 解码器缺失时为 decoder-required，见下）；
	// 最后一行 native 跟随桥接配置。
	wantEngines := []string{"stl", "iges", "step", "3dm", "mesh", "ifc", "dxf", "dwg", "native"}
	if len(engines) != len(wantEngines) {
		t.Fatalf("引擎行数 = %d，want %d：%v", len(engines), len(wantEngines), engines)
	}
	for i, id := range wantEngines {
		if got := engines[i].(map[string]any)["id"]; got != id {
			t.Fatalf("引擎第 %d 行 id = %v，want %s", i, got, id)
		}
	}
	for i := 0; i < 7; i++ {
		if engines[i].(map[string]any)["status"] != "ready" {
			t.Fatalf("引擎 %v 应就绪：%v", engines[i].(map[string]any)["id"], engines[i])
		}
	}
	// DWG 行取决于本机是否检测到 dwg2dxf / CX_DWG_CONVERTER_CMD，只允许这两种状态。
	if st := engines[7].(map[string]any)["status"]; st != "ready" && st != "decoder-required" {
		t.Fatalf("DWG 行状态异常：%v", engines[7])
	}
	if st := engines[8].(map[string]any)["status"]; st != "ready" && st != "bridge-required" {
		t.Fatalf("原生 CAD 行状态异常：%v", engines[8])
	}
}

func TestHomePageEmbedded(t *testing.T) {
	res, err := http.Get(testBase + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !strings.Contains(string(b), "<div id=\"root\"") {
		t.Fatalf("首页未返回内嵌前端页面：status=%d", res.StatusCode)
	}
}

func TestHostGuard(t *testing.T) {
	req, _ := http.NewRequest("GET", testBase+"/api/health", nil)
	req.Host = "evil.example"
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("非本机 Host 应被拒绝，实际=%d", res.StatusCode)
	}
}

func TestUploadRejections(t *testing.T) {
	res, body := uploadBytes(t, "payload.exe", []byte("MZ"))
	if res.StatusCode != 415 || body["code"] != "E_UNSUPPORTED_FORMAT" {
		t.Fatalf("不支持扩展名应 415：%d %v", res.StatusCode, body)
	}
	res, body = uploadBytes(t, "empty.stl", nil)
	if res.StatusCode != 400 || body["code"] != "E_EMPTY_FILE" {
		t.Fatalf("空文件应 400：%d %v", res.StatusCode, body)
	}
}

func TestOversizeRejected(t *testing.T) {
	// 声明 Content-Length 超过 200 MB：服务端应在落盘前直接拒绝。
	// 标准 http.Client 会校验声明与实际长度，这里用原始 TCP 发送请求头。
	addr := strings.TrimPrefix(testBase, "http://")
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("连接失败：%v", err)
	}
	defer conn.Close()
	_, _ = fmt.Fprintf(conn, "POST /api/files?name=toolarge.stl HTTP/1.1\r\nHost: %s\r\nContent-Type: application/octet-stream\r\nContent-Length: %d\r\nConnection: close\r\n\r\n",
		addr, config.MaxFileBytes+1)
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	raw, _ := io.ReadAll(conn)
	resp := string(raw)
	if !strings.Contains(resp, "413") || !strings.Contains(resp, "E_FILE_TOO_LARGE") || !strings.Contains(resp, "200 MB") {
		t.Fatalf("超限应返回 413：%s", resp)
	}
	entries, _ := os.ReadDir(filepath.Join(testData, "uploads"))
	if len(entries) != 0 {
		t.Fatalf("超限请求不应留下文件：%v", entries)
	}
}

func TestSTLFlow(t *testing.T) {
	gear, err := os.ReadFile(filepath.Join(workspaceRoot(), "public", "samples", "spur_gear.stl"))
	if err != nil {
		t.Fatal(err)
	}
	res, body := uploadBytes(t, "齿轮 样件.STL", gear)
	if res.StatusCode != 201 {
		t.Fatalf("上传失败：%d %v", res.StatusCode, body)
	}
	file := subMap(body, "file")
	if file["name"] != "齿轮 样件.STL" || file["formatKey"] != "STL" || file["needsBridge"] != false {
		t.Fatalf("上传记录异常：%v", file)
	}
	if len(file["sha256"].(string)) != 64 {
		t.Fatal("sha256 长度异常")
	}
	if _, leaked := file["inputPath"]; leaked {
		t.Fatal("不应向前端暴露服务器路径")
	}
	id := file["id"].(string)
	if _, err := os.Stat(filepath.Join(testData, "uploads", id+".stl")); err != nil {
		t.Fatal("上传文件未落盘")
	}

	job := convertAndWait(t, id, "")
	if job["status"] != "done" {
		t.Fatalf("转换失败：%v", job["error"])
	}
	if job["progress"].(float64) != 100 {
		t.Fatalf("进度应到 100：%v", job["progress"])
	}
	result := subMap(job, "result")
	if result["representation"] != "solid" {
		t.Fatalf("封闭网格应输出 solid：%v", result["representation"])
	}
	stats := subMap(result, "outputStats")
	// 齿轮网格中存在大量共面齿面：576 个三角面合并为 146 个平面片，仍回读为封闭实体。
	if stats["faces"].(float64) != 146 || stats["closed"] != true {
		t.Fatalf("几何统计异常：%v", stats)
	}
	coplanar := subMap(result, "coplanar")
	if coplanar["enabled"] != true || coplanar["faces"].(float64) != 146 ||
		coplanar["triangles"].(float64) != 576 {
		t.Fatalf("共面合并统计异常：%v", coplanar)
	}
	if job["outputAvailable"] != true || !strings.HasSuffix(job["downloadName"].(string), ".stp") {
		t.Fatalf("输出信息异常：%v", job)
	}
	// 成功后输入副本应立即删除
	entries, _ := os.ReadDir(filepath.Join(testData, "uploads"))
	if len(entries) != 0 {
		t.Fatalf("转换成功后应清空 uploads：%v", entries)
	}

	dl, err := http.Get(testBase + job["downloadUrl"].(string))
	if err != nil {
		t.Fatal(err)
	}
	defer dl.Body.Close()
	if dl.StatusCode != 200 || dl.Header.Get("Content-Type") != "model/step" {
		t.Fatalf("下载异常：%d %s", dl.StatusCode, dl.Header.Get("Content-Type"))
	}
	if !strings.Contains(dl.Header.Get("Content-Disposition"), "filename*=UTF-8''") {
		t.Fatal("缺少 UTF-8 文件名头")
	}
	stepBytes, _ := io.ReadAll(dl.Body)
	step := string(stepBytes)
	for _, marker := range []string{"ISO-10303-21;", "MANIFOLD_SOLID_BREP", "CLOSED_SHELL", "END-ISO-10303-21;"} {
		if !strings.Contains(step, marker) {
			t.Fatalf("STEP 缺少标记 %s", marker)
		}
	}

	_, history := doJSON(t, "GET", "/api/jobs", nil)
	jobs := subList(history, "jobs")
	first := jobs[0].(map[string]any)
	if first["id"] != job["id"] || first["status"] != "done" {
		t.Fatalf("历史记录顺序异常：%v", first)
	}
}

func TestIGESFlow(t *testing.T) {
	iges, err := os.ReadFile(filepath.Join(workspaceRoot(), "tests", "fixtures", "mounting_block.igs"))
	if err != nil {
		t.Fatal(err)
	}
	res, body := uploadBytes(t, "mounting_block.igs", iges)
	if res.StatusCode != 201 {
		t.Fatalf("上传失败：%d %v", res.StatusCode, body)
	}
	file := subMap(body, "file")
	if file["formatKey"] != "IGES" {
		t.Fatalf("格式识别错误：%v", file["formatKey"])
	}
	job := convertAndWait(t, file["id"].(string), "")
	if job["status"] != "done" {
		t.Fatalf("IGES 转换失败：%v", job["error"])
	}
	result := subMap(job, "result")
	if result["engine"] != "OpenCascade (CGO 原生内核)" {
		t.Fatalf("IGES 引擎标识不符：%v", result["engine"])
	}
	if subMap(result, "outputStats")["faces"].(float64) != 6 || result["representation"] != "surface" {
		t.Fatalf("IGES 输出异常：%v", result)
	}
	warned := false
	for _, w := range subList(result, "warnings") {
		if s, ok := w.(string); ok && strings.Contains(s, "曲面") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("应提示曲面/壳体结构：%v", result["warnings"])
	}
	step := getText(t, job["downloadUrl"].(string))
	if !strings.Contains(step, "ADVANCED_FACE") {
		t.Fatal("IGES 转出的 STEP 缺少 ADVANCED_FACE")
	}
}

func TestStepNormalizeFlow(t *testing.T) {
	// STEP / STP 输入：OpenCascade 读入后按 AP214 重新写出，几何不变。
	stepIn, err := os.ReadFile(filepath.Join(workspaceRoot(), "tests", "fixtures", "reference_block.stp"))
	if err != nil {
		t.Fatal(err)
	}
	res, body := uploadBytes(t, "reference_block.step", stepIn)
	if res.StatusCode != 201 {
		t.Fatalf("上传失败：%d %v", res.StatusCode, body)
	}
	file := subMap(body, "file")
	if file["formatKey"] != "STEP" || file["needsBridge"] != false {
		t.Fatalf("STEP 格式识别错误：%v", file)
	}
	job := convertAndWait(t, file["id"].(string), "")
	if job["status"] != "done" {
		t.Fatalf("STEP 规范化失败：%v", job["error"])
	}
	result := subMap(job, "result")
	if result["engine"] != "OpenCascade (CGO 原生内核)" {
		t.Fatalf("STEP 引擎标识不符：%v", result["engine"])
	}
	// 参考样本是封闭实体（4 个面）：回读应仍是封闭实体且面数不变。
	if result["representation"] != "solid" || subMap(result, "outputStats")["faces"].(float64) != 4 {
		t.Fatalf("STEP 输出异常：%v", result)
	}
	out := getText(t, job["downloadUrl"].(string))
	if !strings.Contains(out, "ADVANCED_FACE") || !strings.Contains(out, "AUTOMOTIVE_DESIGN") {
		t.Fatal("STEP 规范化输出缺少 ADVANCED_FACE 或 AP214 标识")
	}
}

func TestNativeCADRequiresBridge(t *testing.T) {
	_ = os.Unsetenv("CX_BRIDGE_CMD")
	_ = os.Unsetenv("CX_CROSSMANAGER_CMD")
	res, body := uploadBytes(t, "assembly.x_t", []byte("PARASOLID placeholder for test"))
	if res.StatusCode != 201 {
		t.Fatalf("上传失败：%d %v", res.StatusCode, body)
	}
	file := subMap(body, "file")
	if file["formatKey"] != "X_T" || file["needsBridge"] != true || file["bridgeConfigured"] != false {
		t.Fatalf("桥接姿态异常：%v", file)
	}
	job := convertAndWait(t, file["id"].(string), "")
	if job["status"] != "error" {
		t.Fatalf("未接入桥接应失败：%v", job)
	}
	jerr := subMap(job, "error")
	if jerr["code"] != "E_BRIDGE_REQUIRED" || !strings.Contains(jerr["message"].(string), "原生 CAD") {
		t.Fatalf("错误码不符：%v", jerr)
	}
	if len(jerr["hint"].(string)) <= 10 || job["outputAvailable"] != false {
		t.Fatalf("桥接提示或输出标记异常：%v", jerr)
	}
	dl, err := http.Get(testBase + "/api/jobs/" + job["id"].(string) + "/download")
	if err != nil {
		t.Fatal(err)
	}
	defer dl.Body.Close()
	if dl.StatusCode != 410 {
		t.Fatalf("无输出文件下载应 410，实际=%d", dl.StatusCode)
	}
	// 失败时保留输入，便于接入桥接后重试
	if _, err := os.Stat(filepath.Join(testData, "uploads", file["id"].(string)+".x_t")); err != nil {
		t.Fatal("失败任务不应删除输入文件")
	}
}

func TestCustomBridgeCommand(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("缺少 node，跳过自定义桥接测试")
	}
	mock := filepath.Join(workspaceRoot(), "tests", "fixtures", "mock-bridge.mjs")
	t.Setenv("CX_BRIDGE_CMD", fmt.Sprintf(`"%s" "%s" {input} {output} {format}`, node, mock))

	_, caps := doJSON(t, "GET", "/api/capabilities", nil)
	bridge := subMap(caps, "bridge")
	if bridge["configured"] != true || bridge["kind"] != "custom" {
		t.Fatalf("桥接状态异常：%v", bridge)
	}
	res, body := uploadBytes(t, "assembly.x_t", []byte("PARASOLID placeholder for test"))
	if res.StatusCode != 201 {
		t.Fatalf("上传失败：%d %v", res.StatusCode, body)
	}
	file := subMap(body, "file")
	if file["bridgeConfigured"] != true {
		t.Fatalf("桥接配置未生效：%v", file)
	}
	job := convertAndWait(t, file["id"].(string), "")
	if job["status"] != "done" {
		t.Fatalf("桥接转换失败：%v", job["error"])
	}
	result := subMap(job, "result")
	if result["engine"] != "自定义桥接命令" || result["representation"] != "solid" ||
		subMap(result, "outputStats")["faces"].(float64) != 4 {
		t.Fatalf("桥接输出异常：%v", result)
	}
}

func TestPostureAndStats(t *testing.T) {
	_, body := doJSON(t, "GET", "/api/security/posture", nil)
	posture := subMap(body, "posture")
	runtimeInfo := subMap(posture, "runtime")
	if runtimeInfo["bindAddress"] != "127.0.0.1" || runtimeInfo["telemetry"] != false || runtimeInfo["externalAssets"] != false {
		t.Fatalf("运行时姿态异常：%v", runtimeInfo)
	}
	checks := subList(posture, "checks")
	if len(checks) < 6 {
		t.Fatalf("检查项不足：%d", len(checks))
	}
	for _, c := range checks {
		if c.(map[string]any)["ok"] != true {
			t.Fatalf("检查项未通过：%v", c)
		}
	}
	cert := subMap(posture, "certificate")
	if cert["status"] != "not_certified" || cert["certificateNumber"] != nil || !strings.Contains(fmt.Sprint(cert["statement"]), "尚未取得证书") {
		t.Fatalf("认证状态必须如实标注：%v", cert)
	}
	hasPending := false
	for _, c := range subList(posture, "controls") {
		if c.(map[string]any)["implemented"] == false {
			hasPending = true
		}
	}
	if !hasPending {
		t.Fatal("应如实标注需组织层面准备的控制项")
	}
	data := subMap(posture, "data")
	if data["historyRecords"].(float64) < 3 {
		t.Fatalf("历史记录统计异常：%v", data)
	}
}

func TestDeleteFile(t *testing.T) {
	res, body := uploadBytes(t, "remove-me.x_t", []byte("placeholder parasolid"))
	if res.StatusCode != 201 {
		t.Fatalf("上传失败：%d", res.StatusCode)
	}
	id := subMap(body, "file")["id"].(string)
	stored := filepath.Join(testData, "uploads", id+".x_t")
	if _, err := os.Stat(stored); err != nil {
		t.Fatal("暂存文件缺失")
	}
	del, delBody := doJSON(t, "DELETE", "/api/files/"+id, nil)
	if del.StatusCode != 200 || delBody["removed"] != true {
		t.Fatalf("删除失败：%d %v", del.StatusCode, delBody)
	}
	if _, err := os.Stat(stored); !os.IsNotExist(err) {
		t.Fatal("删除后文件仍存在")
	}
	again, againBody := doJSON(t, "DELETE", "/api/files/"+id, nil)
	if again.StatusCode != 404 || againBody["code"] != "E_FILE_NOT_FOUND" {
		t.Fatalf("重复删除应 404：%d %v", again.StatusCode, againBody)
	}
}

// 暂存副本从磁盘消失（磁盘清理、外部删除）后，创建任务应返回 410 E_FILE_NOT_FOUND，
// 前端据此回退为重新上传源文件，而不是反复重试一个注定失败的任务。
func TestConvertRejectsMissingStagedFile(t *testing.T) {
	res, body := uploadBytes(t, "ghost.x_t", []byte("placeholder parasolid"))
	if res.StatusCode != 201 {
		t.Fatalf("上传失败：%d", res.StatusCode)
	}
	id := subMap(body, "file")["id"].(string)
	if err := os.Remove(filepath.Join(testData, "uploads", id+".x_t")); err != nil {
		t.Fatal(err)
	}
	res, body = doJSON(t, "POST", "/api/convert", map[string]any{"fileIds": []string{id}})
	if res.StatusCode != 410 || body["code"] != "E_FILE_NOT_FOUND" {
		t.Fatalf("暂存文件缺失应 410 E_FILE_NOT_FOUND：%d %v", res.StatusCode, body)
	}
	// 重复请求得到同样的明确错误，而不是 500
	res, body = doJSON(t, "POST", "/api/convert", map[string]any{"fileIds": []string{id}})
	if res.StatusCode != 410 || body["code"] != "E_FILE_NOT_FOUND" {
		t.Fatalf("再次创建应仍为 410：%d %v", res.StatusCode, body)
	}
}

func TestUnitConversionInches(t *testing.T) {
	const asciiTetra = `solid t
facet normal 0 0 -1
outer loop
vertex 0 0 0
vertex 0 10 0
vertex 10 0 0
endloop
endfacet
facet normal 0 -1 0
outer loop
vertex 0 0 0
vertex 10 0 0
vertex 0 0 10
endloop
endfacet
facet normal -1 0 0
outer loop
vertex 0 0 0
vertex 0 0 10
vertex 0 10 0
endloop
endfacet
facet normal 0.577 0.577 0.577
outer loop
vertex 10 0 0
vertex 0 10 0
vertex 0 0 10
endloop
endfacet
endsolid t
`
	res, body := uploadBytes(t, "inch-tetra.stl", []byte(asciiTetra))
	if res.StatusCode != 201 {
		t.Fatalf("上传失败：%d %v", res.StatusCode, body)
	}
	job := convertAndWait(t, subMap(body, "file")["id"].(string), "in")
	if job["status"] != "done" {
		t.Fatalf("英寸转换失败：%v", job["error"])
	}
	if job["sourceUnit"] != "in" || job["outputUnit"] != "mm" || job["unitScale"].(float64) != 25.4 {
		t.Fatalf("单位换算信息异常：%v", job)
	}
	step := getText(t, job["downloadUrl"].(string))
	if !regexp.MustCompile(`CARTESIAN_POINT\('',\(254\.0,0\.0,0\.0\)\)`).MatchString(step) {
		t.Fatal("坐标未按 25.4 倍放大")
	}
	if !strings.Contains(step, "SI_UNIT(.MILLI.,.METRE.)") {
		t.Fatal("缺少毫米单位声明")
	}
}

func TestCancelQueued(t *testing.T) {
	gear, err := os.ReadFile(filepath.Join(workspaceRoot(), "public", "samples", "spur_gear.stl"))
	if err != nil {
		t.Fatal(err)
	}
	_, b1 := uploadBytes(t, "cancel-first.stl", gear)
	_, b2 := uploadBytes(t, "cancel-second.stl", gear)
	f1 := subMap(b1, "file")["id"].(string)
	f2 := subMap(b2, "file")["id"].(string)

	_, created := doJSON(t, "POST", "/api/convert", map[string]any{"fileIds": []string{f1, f2}})
	jobs := subList(created, "jobs")
	first := jobs[0].(map[string]any)["id"].(string)
	second := jobs[1].(map[string]any)["id"].(string)
	if st := jobs[0].(map[string]any)["status"]; st != "queued" && st != "converting" {
		t.Fatalf("首个任务状态异常：%v", st)
	}
	cancel, cancelBody := doJSON(t, "POST", "/api/jobs/"+first+"/cancel", nil)
	if cancel.StatusCode != 200 || subMap(cancelBody, "job")["status"] != "cancelled" {
		t.Fatalf("取消失败：%d %v", cancel.StatusCode, cancelBody)
	}
	done := waitJob(t, second)
	if done["status"] != "done" {
		t.Fatalf("后续任务应正常完成：%v", done["error"])
	}
	_, got := doJSON(t, "GET", "/api/jobs/"+first, nil)
	cancelled := subMap(got, "job")
	if cancelled["status"] != "cancelled" || cancelled["downloadUrl"] != nil {
		t.Fatalf("取消后的任务状态异常：%v", cancelled)
	}
	_, again := doJSON(t, "POST", "/api/jobs/"+first+"/cancel", nil)
	if subMap(again, "job")["status"] != "cancelled" {
		t.Fatal("重复取消应保持 cancelled")
	}
}

// buildZip 生成包含给定条目的 ZIP 字节。
func buildZip(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	buf := new(bytes.Buffer)
	w := zip.NewWriter(buf)
	for name, data := range entries {
		fw, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func postArchive(t *testing.T, name string, data []byte) (*http.Response, map[string]any) {
	t.Helper()
	res, err := http.Post(testBase+"/api/archive?name="+urlQuery(name), "application/octet-stream", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return res, out
}

func TestArchiveImport(t *testing.T) {
	gear, err := os.ReadFile(filepath.Join(workspaceRoot(), "public", "samples", "spur_gear.stl"))
	if err != nil {
		t.Fatal(err)
	}
	zipBytes := buildZip(t, map[string][]byte{
		"models/gear.stl":  gear,
		"notes/readme.txt": []byte("not a model"),
	})
	res, body := postArchive(t, "models.zip", zipBytes)
	if res.StatusCode != 201 {
		t.Fatalf("ZIP 导入失败：%d %v", res.StatusCode, body)
	}
	files := subList(body, "files")
	rejected := subList(body, "rejected")
	if len(files) != 1 || files[0].(map[string]any)["name"] != "gear.stl" {
		t.Fatalf("导入文件列表异常：%v", files)
	}
	if len(rejected) != 1 || rejected[0].(map[string]any)["code"] != "E_UNSUPPORTED_FORMAT" {
		t.Fatalf("拒绝列表异常：%v", rejected)
	}
	job := convertAndWait(t, files[0].(map[string]any)["id"].(string), "")
	if job["status"] != "done" {
		t.Fatalf("ZIP 内 STL 转换失败：%v", job["error"])
	}

	// 加密标志（通用位 bit0）应被识别为加密包
	encrypted := append([]byte(nil), zipBytes...)
	putLE16(encrypted, 6, 0x0001)
	cd := bytes.Index(encrypted, []byte{0x50, 0x4b, 0x01, 0x02})
	if cd < 0 {
		t.Fatal("未找到中央目录签名")
	}
	putLE16(encrypted, cd+8, 0x0001)
	encRes, encBody := postArchive(t, "locked.zip", encrypted)
	if encRes.StatusCode != 400 || encBody["code"] != "E_ARCHIVE_ENCRYPTED" {
		t.Fatalf("加密包应拒绝：%d %v", encRes.StatusCode, encBody)
	}

	nested := buildZip(t, map[string][]byte{"inner.zip": zipBytes})
	nestRes, nestBody := postArchive(t, "nested.zip", nested)
	if nestRes.StatusCode != 400 || nestBody["code"] != "E_ARCHIVE_NESTED" {
		t.Fatalf("嵌套压缩包应拒绝：%d %v", nestRes.StatusCode, nestBody)
	}
}

func putLE16(b []byte, off int, v uint16) {
	if off+2 <= len(b) {
		b[off] = byte(v)
		b[off+1] = byte(v >> 8)
	}
}

func TestRevealAndClear(t *testing.T) {
	iges, err := os.ReadFile(filepath.Join(workspaceRoot(), "tests", "fixtures", "mounting_block.igs"))
	if err != nil {
		t.Fatal(err)
	}
	_, body := uploadBytes(t, "block.igs", iges)
	job := convertAndWait(t, subMap(body, "file")["id"].(string), "")
	if job["status"] != "done" || job["progress"].(float64) != 100 {
		t.Fatalf("IGES 任务异常：%v", job["error"])
	}
	reveal, revealBody := doJSON(t, "POST", "/api/jobs/"+job["id"].(string)+"/reveal", nil)
	if reveal.StatusCode != 200 || revealBody["directory"] != filepath.Join(testData, "outputs") {
		t.Fatalf("定位接口返回异常：%d %v", reveal.StatusCode, revealBody)
	}

	clear, clearBody := doJSON(t, "POST", "/api/maintenance/clear", nil)
	if clear.StatusCode != 200 || clearBody["cleared"] != true {
		t.Fatalf("清除失败：%d %v", clear.StatusCode, clearBody)
	}
	_, history := doJSON(t, "GET", "/api/jobs", nil)
	if len(subList(history, "jobs")) != 0 {
		t.Fatal("清除后历史记录应为空")
	}
	for _, sub := range []string{"uploads", "outputs", "tmp"} {
		entries, _ := os.ReadDir(filepath.Join(testData, sub))
		if len(entries) != 0 {
			t.Fatalf("%s 应为空，剩余 %v", sub, entries)
		}
	}
	_, postureBody := doJSON(t, "GET", "/api/security/posture", nil)
	if subMap(subMap(postureBody, "posture"), "data")["historyRecords"].(float64) != 0 {
		t.Fatal("清除后统计应为 0")
	}
}

package server

// printrisk_api_test.go 覆盖「打印风险分析」HTTP 端到端流程：
// 上传 OBJ → 创建分析 → 轮询完成 → 获取风险着色网格 / 最近记录 / 一键生成 HTML 报告；以及不支持格式的拒绝。

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"openshapebridge/internal/engine"
)

func waitPrintRiskJob(t *testing.T, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		_, body := doJSON(t, "GET", "/api/print-risk/"+id, nil)
		risk, _ := body["risk"].(map[string]any)
		if risk == nil {
			t.Fatalf("查询分析任务返回异常: %v", body)
		}
		switch risk["status"] {
		case "done", "error", "cancelled":
			return risk
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待打印风险分析超时: %v", risk)
		}
		time.Sleep(120 * time.Millisecond)
	}
}

func TestPrintRiskAPI(t *testing.T) {
	fixture := filepath.Join(workspaceRoot(), "tests", "fixtures", "cube.obj")
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Skipf("缺少 fixture: %v", err)
	}
	res, uploaded := uploadBytes(t, "cube.obj", raw)
	if res.StatusCode != 201 && res.StatusCode != 200 {
		t.Fatalf("上传模型失败: %d %v", res.StatusCode, uploaded)
	}
	fileRec, _ := uploaded["file"].(map[string]any)
	fileID, _ := fileRec["id"].(string)
	if fileID == "" {
		t.Fatalf("上传响应缺少 file.id: %v", uploaded)
	}

	res, created := doJSON(t, "POST", "/api/print-risk", map[string]any{"fileId": fileID})
	if res.StatusCode != 202 {
		t.Fatalf("创建分析任务应返回 202，实际 %d %v", res.StatusCode, created)
	}
	createdRisk, _ := created["risk"].(map[string]any)
	jobID, _ := createdRisk["id"].(string)
	if jobID == "" {
		t.Fatalf("创建分析响应缺少 risk.id: %v", created)
	}

	risk := waitPrintRiskJob(t, jobID)
	if risk["status"] != "done" {
		t.Fatalf("分析应成功，实际 status=%v error=%v", risk["status"], risk["error"])
	}
	result, _ := risk["result"].(map[string]any)
	summary, _ := result["summary"].(map[string]any)
	if summary == nil {
		t.Fatalf("分析结果缺少 summary: %v", result)
	}
	faces, _ := summary["faces"].(float64)
	if faces <= 0 {
		t.Errorf("summary.faces 应大于 0，实际 %v", summary["faces"])
	}
	if summary["highFaces"].(float64) != 0 {
		t.Errorf("10×20×30 mm 方块不应有高风险面，实际 %v", summary["highFaces"])
	}
	// 10×20×30 mm 方块最小壁厚应为 10 mm。
	if minMM, _ := summary["minThicknessMM"].(float64); minMM < 9.9 || minMM > 10.1 {
		t.Errorf("最小壁厚应约 10 mm，实际 %v", summary["minThicknessMM"])
	}

	// 风险着色网格：应返回 OSBRISK1 二进制。
	meshReq, _ := http.NewRequest("GET", testBase+"/api/print-risk/"+jobID+"/mesh", nil)
	meshRes, err := http.DefaultClient.Do(meshReq)
	if err != nil {
		t.Fatalf("获取风险网格失败: %v", err)
	}
	meshBody, _ := io.ReadAll(meshRes.Body)
	meshRes.Body.Close()
	if meshRes.StatusCode != 200 || len(meshBody) < 12 || string(meshBody[:8]) != "OSBRISK1" {
		t.Fatalf("风险网格应返回 OSBRISK1，实际 status=%d len=%d", meshRes.StatusCode, len(meshBody))
	}

	// 最近记录应包含本次任务。
	_, listBody := doJSON(t, "GET", "/api/print-risk", nil)
	jobs, _ := listBody["jobs"].([]any)
	found := false
	for _, it := range jobs {
		if m, _ := it.(map[string]any); m != nil && m["id"] == jobID {
			found = true
		}
	}
	if !found {
		t.Errorf("最近分析记录应包含本次任务 %s，实际 %v", jobID, jobs)
	}

	// 一键生成报告：应返回自包含 HTML 报告，含标题与源文件名。
	repReq, _ := http.NewRequest("GET", testBase+"/api/print-risk/"+jobID+"/report", nil)
	repRes, err := http.DefaultClient.Do(repReq)
	if err != nil {
		t.Fatalf("生成报告失败: %v", err)
	}
	repBody, _ := io.ReadAll(repRes.Body)
	repRes.Body.Close()
	if repRes.StatusCode != 200 {
		t.Fatalf("报告应返回 200，实际 %d %s", repRes.StatusCode, string(repBody[:min(len(repBody), 200)]))
	}
	html := string(repBody)
	if !strings.Contains(html, "打印风险分析报告") || !strings.Contains(html, "cube.obj") {
		t.Errorf("报告内容缺少标题或源文件名")
	}
	if ct := repRes.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("报告 Content-Type 应为 text/html，实际 %s", ct)
	}
	if cd := repRes.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Errorf("报告应作为附件下载，实际 Content-Disposition=%s", cd)
	}
	if !strings.Contains(html, "薄壁检测结果") || !strings.Contains(html, "薄壁区域数量") {
		t.Errorf("报告应包含薄壁检测结果区块")
	}

	// 「薄壁区间设置」：保存自定义区间后应基于快照重算并持久化。
	custom := map[string]any{
		"areaThresholdMM2": 1.0,
		"bands": []map[string]any{
			{"key": "high", "minMM": 0.0, "maxMM": 0.3, "color": "#ff1200"},
			{"key": "medium", "minMM": 0.3, "maxMM": 0.8, "color": "#ff9529"},
			{"key": "low", "minMM": 0.8, "maxMM": 0.0, "color": "#a5a5a5"},
		},
	}
	setRes, setBody := doJSON(t, "POST", "/api/print-risk/"+jobID+"/thin-wall", custom)
	if setRes.StatusCode != 200 {
		t.Fatalf("保存薄壁区间设置应返回 200，实际 %d %v", setRes.StatusCode, setBody)
	}
	tw, _ := setBody["thinWall"].(map[string]any)
	settings, _ := tw["settings"].(map[string]any)
	if settings["areaThresholdMM2"].(float64) != 1.0 {
		t.Errorf("薄壁区间设置未生效: %v", settings)
	}
	bands, _ := settings["bands"].([]any)
	if len(bands) != 3 || bands[0].(map[string]any)["label"] != "(0, 0.3)" {
		t.Errorf("薄壁区间标签未更新: %v", bands)
	}

	// 再次查询任务与报告，确认设置已持久化。
	_, refreshed := doJSON(t, "GET", "/api/print-risk/"+jobID, nil)
	refreshedRisk, _ := refreshed["risk"].(map[string]any)
	refreshedResult, _ := refreshedRisk["result"].(map[string]any)
	refreshedTW, _ := refreshedResult["thinWall"].(map[string]any)
	refreshedSettings, _ := refreshedTW["settings"].(map[string]any)
	if refreshedSettings["areaThresholdMM2"].(float64) != 1.0 {
		t.Errorf("薄壁区间设置未持久化到任务结果: %v", refreshedTW)
	}

	// 非法区间应返回 400。
	bad := map[string]any{
		"areaThresholdMM2": 1.0,
		"bands": []map[string]any{
			{"key": "high", "minMM": 0.0, "maxMM": 0.5, "color": "#ff1200"},
			{"key": "medium", "minMM": 0.6, "maxMM": 1.2, "color": "#ff9529"},
			{"key": "low", "minMM": 1.2, "maxMM": 0.0, "color": "#a5a5a5"},
		},
	}
	badRes, badBody := doJSON(t, "POST", "/api/print-risk/"+jobID+"/thin-wall", bad)
	if badRes.StatusCode != 400 {
		t.Errorf("不连续的薄壁区间应返回 400，实际 %d %v", badRes.StatusCode, badBody)
	}
}

func TestPrintRiskRejectsUnsupportedFormat(t *testing.T) {
	fixture := filepath.Join(workspaceRoot(), "tests", "fixtures", "cube.ply")
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Skipf("缺少 fixture: %v", err)
	}
	res, uploaded := uploadBytes(t, "cube.ply", raw)
	if res.StatusCode != 201 && res.StatusCode != 200 {
		t.Fatalf("上传失败: %d %v", res.StatusCode, uploaded)
	}
	fileRec, _ := uploaded["file"].(map[string]any)
	fileID, _ := fileRec["id"].(string)
	res, body := doJSON(t, "POST", "/api/print-risk", map[string]any{"fileId": fileID})
	if res.StatusCode != 415 {
		t.Fatalf("PLY 不在打印风险分析支持范围，应返回 415，实际 %d %v", res.StatusCode, body)
	}
	if body["code"] != "E_PRINT_RISK_UNSUPPORTED" {
		t.Errorf("期望 E_PRINT_RISK_UNSUPPORTED，实际 %v", body["code"])
	}
}

// 没有薄壁区域时，拷贝出去的任务结果必须仍把 regions / bins 序列化为 []，
// 否则前端按数组渲染（result.regions.length）会在结果页崩溃。
func TestClonePrintRiskJobKeepsEmptySlicesAsJSONArray(t *testing.T) {
	job := &PrintRiskJob{ID: "pr-empty", Result: &engine.PrintRiskResult{}}
	cloned := clonePrintRiskJobLocked(job)
	raw, err := json.Marshal(cloned.Result)
	if err != nil {
		t.Fatalf("序列化结果失败: %v", err)
	}
	for _, field := range []string{`"regions":[]`, `"bins":[]`} {
		if !strings.Contains(string(raw), field) {
			t.Errorf("空列表应序列化为 %s，实际 %s", field, raw)
		}
	}
}

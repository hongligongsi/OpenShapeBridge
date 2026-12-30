package server

// cnc_api_test.go 覆盖「CNC 制造分析」HTTP 端到端流程：
// 上传单零件 STEP → 创建分析 → 轮询完成 → 问题与建议 / 着色网格 / 最近记录 / HTML 报告；
// 以及不支持格式、装配体 STEP 的明确拒绝。

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func waitCNCJob(t *testing.T, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		_, body := doJSON(t, "GET", "/api/cnc-analysis/"+id, nil)
		cncJob, _ := body["cnc"].(map[string]any)
		if cncJob == nil {
			t.Fatalf("查询分析任务返回异常: %v", body)
		}
		switch cncJob["status"] {
		case "done", "error", "cancelled":
			return cncJob
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 CNC 制造分析超时: %v", cncJob)
		}
		time.Sleep(120 * time.Millisecond)
	}
}

func uploadFixtureForCNC(t *testing.T, name string) string {
	t.Helper()
	fixture := filepath.Join(workspaceRoot(), "tests", "fixtures", name)
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Skipf("缺少 fixture: %v", err)
	}
	res, uploaded := uploadBytes(t, name, raw)
	if res.StatusCode != 201 && res.StatusCode != 200 {
		t.Fatalf("上传模型失败: %d %v", res.StatusCode, uploaded)
	}
	fileRec, _ := uploaded["file"].(map[string]any)
	fileID, _ := fileRec["id"].(string)
	if fileID == "" {
		t.Fatalf("上传响应缺少 file.id: %v", uploaded)
	}
	return fileID
}

func TestCNCAPI(t *testing.T) {
	fileID := uploadFixtureForCNC(t, "cnc_part.step")

	res, created := doJSON(t, "POST", "/api/cnc-analysis", map[string]any{"fileId": fileID})
	if res.StatusCode != 202 {
		t.Fatalf("创建 CNC 分析任务应返回 202，实际 %d %v", res.StatusCode, created)
	}
	createdCNC, _ := created["cnc"].(map[string]any)
	jobID, _ := createdCNC["id"].(string)
	if jobID == "" {
		t.Fatalf("创建分析响应缺少 cnc.id: %v", created)
	}

	cncJob := waitCNCJob(t, jobID)
	if cncJob["status"] != "done" {
		t.Fatalf("CNC 分析应成功，实际 status=%v error=%v", cncJob["status"], cncJob["error"])
	}
	result, _ := cncJob["result"].(map[string]any)
	summary, _ := result["summary"].(map[string]any)
	if summary == nil {
		t.Fatalf("分析结果缺少 summary: %v", result)
	}
	if high, _ := summary["highRiskCount"].(float64); high <= 0 {
		t.Errorf("cnc_part.step 应至少有一项高风险，实际 highRiskCount=%v", summary["highRiskCount"])
	}
	if holes, _ := summary["holeCount"].(float64); holes < 2 {
		t.Errorf("应识别至少 2 个孔，实际 holeCount=%v", summary["holeCount"])
	}
	if sharps, _ := summary["sharpCornerCount"].(float64); sharps < 4 {
		t.Errorf("方腔应识别至少 4 条尖角边，实际 sharpCornerCount=%v", summary["sharpCornerCount"])
	}
	issues, _ := result["issues"].([]any)
	if len(issues) == 0 {
		t.Fatalf("问题清单不应为空")
	}
	hasSuggestion, hasDeep := false, false
	for _, it := range issues {
		m, _ := it.(map[string]any)
		if m == nil {
			continue
		}
		if s, _ := m["suggestion"].(string); s != "" {
			hasSuggestion = true
		}
		if m["category"] == "deep_hole" {
			hasDeep = true
		}
	}
	if !hasSuggestion {
		t.Errorf("问题清单应包含修改建议")
	}
	if !hasDeep {
		t.Errorf("应命中 deep_hole 类别问题")
	}
	if checks, _ := result["summary"].(map[string]any)["checks"].([]any); len(checks) != 19 {
		t.Errorf("检查项汇总应返回 19 项，实际 %d", len(checks))
	}

	// 问题着色网格：应返回 OSBRISK1 二进制并带 X-CNC-Mesh 头。
	meshReq, _ := http.NewRequest("GET", testBase+"/api/cnc-analysis/"+jobID+"/mesh", nil)
	meshRes, err := http.DefaultClient.Do(meshReq)
	if err != nil {
		t.Fatalf("获取问题着色网格失败: %v", err)
	}
	meshBody, _ := io.ReadAll(meshRes.Body)
	meshRes.Body.Close()
	if meshRes.StatusCode != 200 || len(meshBody) < 12 || string(meshBody[:8]) != "OSBRISK1" {
		t.Fatalf("着色网格应返回 OSBRISK1，实际 status=%d len=%d", meshRes.StatusCode, len(meshBody))
	}
	if meshRes.Header.Get("X-CNC-Mesh") != "OSBRISK1" {
		t.Errorf("着色网格应带 X-CNC-Mesh 响应头")
	}

	// 最近记录应包含本次任务。
	_, listBody := doJSON(t, "GET", "/api/cnc-analysis", nil)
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

	// 一键生成报告：自包含 HTML，含标题、源文件名、问题建议与下载头。
	repReq, _ := http.NewRequest("GET", testBase+"/api/cnc-analysis/"+jobID+"/report", nil)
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
	for _, want := range []string{
		"CNC 制造分析报告", "cnc_part.step", "修改建议", "风险等级",
		"19 项", "底部R角检测", "通尖角边检测", "盲尖角边检测",
		"STL模型检测", "检测相同特征", "内部结构检测", "启发式与局限",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("报告内容缺少 %q", want)
		}
	}
	if ct := repRes.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("报告 Content-Type 应为 text/html，实际 %s", ct)
	}
	if cd := repRes.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Errorf("报告应作为附件下载，实际 Content-Disposition=%s", cd)
	}
}

func TestCNCRejectsUnsupportedFormat(t *testing.T) {
	fileID := uploadFixtureForCNC(t, "cube.obj")
	res, body := doJSON(t, "POST", "/api/cnc-analysis", map[string]any{"fileId": fileID})
	if res.StatusCode != 415 {
		t.Fatalf("非 STEP 应返回 415，实际 %d %v", res.StatusCode, body)
	}
	if body["code"] != "E_CNC_UNSUPPORTED" {
		t.Errorf("错误码应为 E_CNC_UNSUPPORTED，实际 %v", body["code"])
	}
}

func TestCNCRejectsAssembly(t *testing.T) {
	fileID := uploadFixtureForCNC(t, "assembly.step")
	res, created := doJSON(t, "POST", "/api/cnc-analysis", map[string]any{"fileId": fileID})
	if res.StatusCode != 202 {
		t.Fatalf("装配体先提交任务应返回 202（异步分析时拒绝），实际 %d %v", res.StatusCode, created)
	}
	createdCNC, _ := created["cnc"].(map[string]any)
	jobID, _ := createdCNC["id"].(string)
	if jobID == "" {
		t.Fatalf("创建分析响应缺少 cnc.id: %v", created)
	}
	cncJob := waitCNCJob(t, jobID)
	if cncJob["status"] != "error" {
		t.Fatalf("装配体分析应失败，实际 status=%v", cncJob["status"])
	}
	errObj, _ := cncJob["error"].(map[string]any)
	if errObj == nil || errObj["code"] != "E_CNC_ASSEMBLY_UNSUPPORTED" {
		t.Errorf("装配体错误码应为 E_CNC_ASSEMBLY_UNSUPPORTED，实际 %v", cncJob["error"])
	}
}

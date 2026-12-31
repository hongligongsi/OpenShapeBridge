package server

// split_api_test.go 覆盖装配体拆分的 HTTP 端到端流程：
// 上传 STEP 装配体 → POST /api/split → 轮询到 done → 逐件下载 / 预览；以及不支持格式的拒绝。

import (
	"encoding/binary"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func waitSplitJob(t *testing.T, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		_, body := doJSON(t, "GET", "/api/split/"+id, nil)
		split, _ := body["split"].(map[string]any)
		if split == nil {
			t.Fatalf("查询拆分任务返回异常: %v", body)
		}
		switch split["status"] {
		case "done", "error", "cancelled":
			return split
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待拆分任务超时: %v", split)
		}
		time.Sleep(120 * time.Millisecond)
	}
}

func TestSplitStepAssemblyAPI(t *testing.T) {
	fixture := filepath.Join(workspaceRoot(), "tests", "fixtures", "assembly.step")
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Skipf("缺少装配体 fixture: %v", err)
	}
	res, uploaded := uploadBytes(t, "assembly.step", raw)
	if res.StatusCode != 201 && res.StatusCode != 200 {
		t.Fatalf("上传装配体失败: %d %v", res.StatusCode, uploaded)
	}
	fileRec, _ := uploaded["file"].(map[string]any)
	fileID, _ := fileRec["id"].(string)
	if fileID == "" {
		t.Fatalf("上传响应缺少 file.id: %v", uploaded)
	}

	res, created := doJSON(t, "POST", "/api/split", map[string]any{"fileId": fileID})
	if res.StatusCode != 202 {
		t.Fatalf("创建拆分任务应返回 202，实际 %d %v", res.StatusCode, created)
	}
	createdSplit, _ := created["split"].(map[string]any)
	jobID, _ := createdSplit["id"].(string)
	if jobID == "" {
		t.Fatalf("创建拆分响应缺少 split.id: %v", created)
	}

	split := waitSplitJob(t, jobID)
	if split["status"] != "done" {
		t.Fatalf("拆分应成功，实际 status=%v error=%v", split["status"], split["error"])
	}
	partsAny, _ := split["parts"].([]any)
	if len(partsAny) != 2 {
		t.Fatalf("应拆出 2 个零件，实际 %d（%v）", len(partsAny), split["parts"])
	}
	var partID string
	for _, p := range partsAny {
		pm, _ := p.(map[string]any)
		if pm["ext"] != "stp" {
			t.Errorf("STEP 拆分零件扩展名应为 stp，实际 %v", pm["ext"])
		}
		if pid, _ := pm["id"].(string); pid != "" && partID == "" {
			partID = pid
		}
	}
	if split["hasAssembly"] != true {
		t.Errorf("拆分结果应标记 hasAssembly=true，实际 %v", split["hasAssembly"])
	}
	for _, p := range partsAny {
		pm, _ := p.(map[string]any)
		bbox, _ := pm["bbox"].(map[string]any)
		if bbox == nil || bbox["min"] == nil || bbox["max"] == nil {
			t.Errorf("零件缺少包围盒元数据: %v", pm)
		}
		if _, ok := pm["volume"].(float64); !ok {
			t.Errorf("零件缺少体积元数据: %v", pm)
		}
	}
	if partID == "" {
		t.Fatal("零件缺少 id")
	}

	// 整体联动网格：OSBPART1 头 + 2 个零件。
	asmReq, _ := http.NewRequest("GET", testBase+"/api/split/"+jobID+"/assembly", nil)
	asmRes, err := http.DefaultClient.Do(asmReq)
	if err != nil {
		t.Fatalf("获取整体网格失败: %v", err)
	}
	asmBody, _ := io.ReadAll(asmRes.Body)
	asmRes.Body.Close()
	if asmRes.StatusCode != 200 || len(asmBody) < 12 {
		t.Fatalf("整体网格应返回 200 且非空，实际 status=%d bytes=%d", asmRes.StatusCode, len(asmBody))
	}
	if string(asmBody[:8]) != "OSBPART1" {
		t.Errorf("整体网格魔数应为 OSBPART1，实际 %q", string(asmBody[:8]))
	}
	if count := binary.LittleEndian.Uint32(asmBody[8:12]); count != 2 {
		t.Errorf("整体网格零件数应为 2，实际 %d", count)
	}

	// 逐件下载：应返回非空 STEP 文件。
	dlReq, _ := http.NewRequest("GET", testBase+"/api/split/"+jobID+"/parts/"+partID+"/download", nil)
	dlRes, err := http.DefaultClient.Do(dlReq)
	if err != nil {
		t.Fatalf("下载零件失败: %v", err)
	}
	dlBody, _ := io.ReadAll(dlRes.Body)
	dlRes.Body.Close()
	if dlRes.StatusCode != 200 || len(dlBody) < 200 {
		t.Fatalf("零件下载应返回有效 STEP，实际 status=%d bytes=%d", dlRes.StatusCode, len(dlBody))
	}
	if !strings.Contains(string(dlBody), "ISO-10303-21") {
		t.Errorf("下载内容不是 STEP 文本")
	}

	// 逐件预览：STEP 零件应按需三角化为 STL 返回。
	pvReq, _ := http.NewRequest("GET", testBase+"/api/split/"+jobID+"/parts/"+partID+"/preview", nil)
	pvRes, err := http.DefaultClient.Do(pvReq)
	if err != nil {
		t.Fatalf("零件预览失败: %v", err)
	}
	pvBody, _ := io.ReadAll(pvRes.Body)
	pvRes.Body.Close()
	if pvRes.StatusCode != 200 || len(pvBody) == 0 {
		t.Fatalf("零件预览应返回 STL，实际 status=%d bytes=%d body=%s", pvRes.StatusCode, len(pvBody), string(pvBody[:min(len(pvBody), 200)]))
	}
	if ct := pvRes.Header.Get("Content-Type"); !strings.Contains(ct, "stl") {
		t.Errorf("预览 Content-Type 应为 STL，实际 %s", ct)
	}
}

func TestSplitRejectsUnsupportedFormat(t *testing.T) {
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
	res, body := doJSON(t, "POST", "/api/split", map[string]any{"fileId": fileID})
	if res.StatusCode != 415 {
		t.Fatalf("PLY 不在拆分支持范围，应返回 415，实际 %d %v", res.StatusCode, body)
	}
	if body["code"] != "E_SPLIT_UNSUPPORTED" {
		t.Errorf("期望 E_SPLIT_UNSUPPORTED，实际 %v", body["code"])
	}
}

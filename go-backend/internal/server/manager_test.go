package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"openshapebridge/internal/engine"
)

// Manager 级回归测试：直接驱动任务管理器，不经过 HTTP 与 worker 子进程，
// 覆盖「任务失败 / 取消后中间产物必须清理」与「tmp 目录按保留期过期清理」。

// newTestManager 创建一个使用独立数据目录的 Manager，不干扰全局 testServer。
func newTestManager(t *testing.T, name string) *Manager {
	t.Helper()
	m, err := NewManager(filepath.Join(testData, name), func(map[string]any) {})
	if err != nil {
		t.Fatalf("创建 Manager 失败：%v", err)
	}
	t.Cleanup(m.Shutdown)
	return m
}

// stageActiveJob 把一个「正在转换」的任务放进 Manager，并在 tmp 目录写出它的中间产物：
// 部分写出的目标文件，以及非 STP 输出时会存在的中间 STEP。
func stageActiveJob(t *testing.T, m *Manager) *Job {
	t.Helper()
	job := &Job{
		ID: newID(), FileID: "f-" + newID(), Name: "part.stl", Ext: "stl",
		FormatKey: "STL", FormatLabel: "STL", Status: "converting",
		Phase: "writing", Stage: "正在生成 STEP 实体", CreatedAt: nowMs(),
		TempOutput: filepath.Join(m.tmpDir, "partial.stp"),
	}
	for _, p := range []string{job.TempOutput, job.TempOutput + ".step.tmp"} {
		if err := os.WriteFile(p, []byte("partial"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m.mu.Lock()
	m.jobs[job.ID] = job
	m.active = job
	m.mu.Unlock()
	return job
}

func assertTmpEmpty(t *testing.T, m *Manager) {
	t.Helper()
	entries, err := os.ReadDir(m.tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("tmp 目录应已清空，仍残留：%v", names)
	}
}

// 回归：任务失败或被取消时，部分写出的目标文件与中间 STEP 都必须被删除。
// 此前 settleLocked 先清空了 job.TempOutput，随后的删除判断永远为假，
// 失败任务会一直残留到下次启动，违背「临时文件最多保留 N 小时」的承诺。
func TestTempOutputRemovedOnFailureAndCancel(t *testing.T) {
	m := newTestManager(t, "tmp-clean")

	job := stageActiveJob(t, m)
	m.mu.Lock()
	m.failJobLocked(job, &JobError{Code: "E_TIMEOUT", Message: "转换超时"})
	m.mu.Unlock()
	if job.Status != "error" || job.TempOutput != "" {
		t.Fatalf("失败后状态异常：status=%s tempOutput=%q", job.Status, job.TempOutput)
	}
	assertTmpEmpty(t, m)

	job = stageActiveJob(t, m)
	if _, err := m.CancelJob(job.ID); err != nil {
		t.Fatalf("取消失败：%v", err)
	}
	if job.Status != "cancelled" {
		t.Fatalf("取消后状态异常：%s", job.Status)
	}
	assertTmpEmpty(t, m)
}

// 回归：tmp 目录中超过保留期的残留文件应被定期清理；保留期内的文件不动。
func TestCleanupExpiredSweepsTmp(t *testing.T) {
	m := newTestManager(t, "tmp-expire")
	stale := filepath.Join(m.tmpDir, "stale.stp")
	fresh := filepath.Join(m.tmpDir, "fresh.stp")
	for _, p := range []string{stale, fresh} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	expired := time.Now().Add(-m.retentionMs - time.Hour)
	if err := os.Chtimes(stale, expired, expired); err != nil {
		t.Fatal(err)
	}

	m.cleanupExpired(true)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("超过保留期的临时文件应被清理")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("保留期内的临时文件不应被删除")
	}
}

// 回归：登记记录还在但暂存文件已从磁盘消失时，创建任务应明确返回 410 E_FILE_NOT_FOUND，
// 而不是排一个注定在读文件时失败的任务；前端据此回退为重新上传。
func TestCreateJobsRejectsMissingStagedFile(t *testing.T) {
	m := newTestManager(t, "missing-staged")
	staged := filepath.Join(m.uploadsDir, "ghost.stl")
	if err := os.WriteFile(staged, []byte("solid"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := m.RegisterFile(&FileRecord{
		ID: newID(), Name: "ghost.stl", Ext: "stl", FormatKey: "STL", FormatLabel: "STL",
		Size: 5, InputPath: staged, CreatedAt: nowMs(),
	})
	if err := os.Remove(staged); err != nil {
		t.Fatal(err)
	}

	if _, err := m.CreateJobs([]string{rec.ID}, "mm", "STP"); err == nil {
		t.Fatal("暂存文件缺失时应拒绝创建任务")
	} else if pe := engine.ToPublicError(err); pe.Code != "E_FILE_NOT_FOUND" || pe.Status != 410 {
		t.Fatalf("应返回 410 E_FILE_NOT_FOUND，实际：%v", err)
	}
	// 失效的登记记录应一并移除，避免后续请求反复命中
	if m.GetFileRecord(rec.ID) != nil {
		t.Fatal("失效的文件登记应被移除")
	}
	if len(m.queue) != 0 || len(m.jobs) != 0 {
		t.Fatal("不应创建任何任务")
	}
}

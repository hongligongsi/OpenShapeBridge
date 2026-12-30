
// workrecords.go 实现「任务工作记录」的统一聚合查询（GET /api/work-records）：
// 把四个模块的任务记录——模型格式转换、装配体拆分、打印风险分析、CNC 制造分析——
// 合并成同一份按创建时间倒序的列表，供「任务工作记录」页面完整展示与跳转。
// 该接口只读取各管理器当前保留的记录，不改变任何模块原有接口、存储或清理策略。

package server

import (
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
)

// WorkRecord 是任务工作记录页面展示的统一记录项（跨四个业务模块）。
type WorkRecord struct {
	Key             string    `json:"key"`             // 唯一键：<module>:<id>
	Module          string    `json:"module"`          // convert | split | print-risk | cnc
	ModuleLabel     string    `json:"moduleLabel"`     // 模型格式转换 / 装配体拆分 / 打印风险分析 / CNC 制造分析
	ID              string    `json:"id"`              // 各模块内部任务 ID
	SourceName      string    `json:"sourceName"`      // 源文件名
	FormatKey       string    `json:"formatKey"`       // 输入格式标识
	FormatLabel     string    `json:"formatLabel"`     // 输入格式显示名
	Size            int64     `json:"size"`            // 源文件大小（字节）
	Status          string    `json:"status"`          // done | active | error | cancelled
	StatusLabel     string    `json:"statusLabel"`     // 已完成 / 进行中 / 失败 / 已取消
	Progress        *int      `json:"progress"`        // 0–100，未知时为 null
	Stage           string    `json:"stage"`           // 当前阶段 / 结果摘要
	CreatedAt       int64     `json:"createdAt"`       // 创建时间（毫秒）
	FinishedAt      *int64    `json:"finishedAt,omitempty"`
	Error           *JobError `json:"error,omitempty"`
	Facts           []string  `json:"facts"`           // 列表上显示的要点（输出格式、数量、风险统计等）
	OutputAvailable bool      `json:"outputAvailable"` // 仅格式转换：输出仍可下载
	OutputExpired   bool      `json:"outputExpired"`   // 仅格式转换：输出已过期清理
	OutputExt       string    `json:"outputExt,omitempty"`
	DownloadName    string    `json:"downloadName,omitempty"`
	PartsCount      int       `json:"partsCount,omitempty"`      // 仅装配体拆分
	ReportAvailable bool      `json:"reportAvailable,omitempty"` // 仅打印风险 / CNC：可生成报告
}

// normalizeWorkStatus 把各模块的细粒度状态归一为页面使用的四种状态。
func normalizeWorkStatus(raw string) (string, string) {
	switch raw {
	case "done":
		return "done", "已完成"
	case "error":
		return "error", "失败"
	case "cancelled":
		return "cancelled", "已取消"
	case "queued", "converting", "splitting", "analyzing":
		return "active", "进行中"
	default:
		return raw, raw
	}
}

// formatFactNumber 把任务结果里的数字字段（float64 / int）转成可读整数文本。
func formatFactNumber(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(math.Round(n)), true
	case int:
		return int64(n), true
	case int64:
		return n, true
	default:
		return 0, false
	}
}

// WorkRecords 返回「模型格式转换」模块的全部转换记录（含排队、进行中、完成、失败、取消）。
func (m *Manager) WorkRecords() []WorkRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]WorkRecord, 0, len(m.history))
	for _, id := range m.history {
		job := m.jobs[id]
		if job == nil {
			continue
		}
		hasOutput := job.Status == "done" && job.OutputFile != ""
		outputExpired := job.Status == "done" && !hasOutput
		status, label := normalizeWorkStatus(job.Status)
		facts := make([]string, 0, 4)
		outputExt := strings.ToUpper(job.OutputExt)
		if outputExt == "" {
			outputExt = "STP"
		}
		facts = append(facts, fmt.Sprintf("%s → %s", job.FormatLabel, outputExt))
		if job.Result != nil {
			switch fmt.Sprint(job.Result["representation"]) {
			case "solid":
				facts = append(facts, "封闭实体")
			case "surface":
				facts = append(facts, "曲面壳体")
			}
			if faces, ok := formatFactNumber(job.Result["faces"]); ok && faces > 0 {
				facts = append(facts, fmt.Sprintf("%s %s 面", outputExt, formatFactNumberText(faces)))
			}
			if tris, ok := formatFactNumber(job.Result["triangles"]); ok && tris > 0 {
				facts = append(facts, fmt.Sprintf("%s 三角面", formatFactNumberText(tris)))
			}
			if bytes, ok := formatFactNumber(job.Result["bytes"]); ok && bytes > 0 {
				facts = append(facts, "输出 "+formatBytesHuman(bytes))
			}
			if warnings, ok := job.Result["warnings"].([]any); ok && len(warnings) > 0 {
				facts = append(facts, fmt.Sprintf("%d 条质量提示", len(warnings)))
			}
		}
		if outputExpired {
			facts = append(facts, "输出已过期清理")
		}
		out = append(out, WorkRecord{
			Key: "convert:" + job.ID, Module: "convert", ModuleLabel: "模型格式转换",
			ID: job.ID, SourceName: job.Name, FormatKey: job.FormatKey, FormatLabel: job.FormatLabel,
			Size: job.Size, Status: status, StatusLabel: label, Progress: intPtrCopy(job.Progress),
			Stage: job.Stage, CreatedAt: job.CreatedAt, FinishedAt: int64PtrCopy(job.FinishedAt),
			Error: cloneJobError(job.Error), Facts: facts,
			OutputAvailable: hasOutput, OutputExpired: outputExpired,
			OutputExt: job.OutputExt, DownloadName: job.DownloadName,
		})
	}
	return out
}

// WorkRecords 返回「装配体拆分」模块的全部拆分记录。
func (m *SplitManager) WorkRecords() []WorkRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]WorkRecord, 0, len(m.order))
	for _, id := range m.order {
		job := m.jobs[id]
		if job == nil {
			continue
		}
		status, label := normalizeWorkStatus(job.Status)
		facts := make([]string, 0, 3)
		if job.OutputLabel != "" {
			facts = append(facts, "输出 "+job.OutputLabel)
		}
		if job.SplitMode == "structure" {
			facts = append(facts, "按结构树拆分")
		} else if job.SplitMode == "components" {
			facts = append(facts, "按连通壳体拆分")
		}
		if job.Status == "done" {
			facts = append(facts, fmt.Sprintf("%d 个零件", len(job.Parts)))
		}
		if job.TotalTriangles > 0 {
			facts = append(facts, fmt.Sprintf("%s 三角面", formatFactNumberText(int64(job.TotalTriangles))))
		}
		out = append(out, WorkRecord{
			Key: "split:" + job.ID, Module: "split", ModuleLabel: "装配体拆分",
			ID: job.ID, SourceName: job.SourceName, FormatKey: job.FormatKey, FormatLabel: job.FormatLabel,
			Size: job.Size, Status: status, StatusLabel: label, Progress: intPtrCopy(job.Progress),
			Stage: job.Stage, CreatedAt: job.CreatedAt, FinishedAt: int64PtrCopy(job.FinishedAt),
			Error: cloneJobError(job.Error), Facts: facts, PartsCount: len(job.Parts),
		})
	}
	return out
}

// WorkRecords 返回「打印风险分析」模块的全部分析记录。
func (m *PrintRiskManager) WorkRecords() []WorkRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]WorkRecord, 0, len(m.order))
	for _, id := range m.order {
		job := m.jobs[id]
		if job == nil {
			continue
		}
		status, label := normalizeWorkStatus(job.Status)
		facts := make([]string, 0, 3)
		reportAvailable := false
		if job.Result != nil {
			s := job.Result.Summary
			facts = append(facts, fmt.Sprintf("薄壁区域 %d 处", s.ThinWallCount))
			facts = append(facts, fmt.Sprintf("高 %d / 中 %d / 低 %d 面片", s.HighFaces, s.MediumFaces, s.LowFaces))
			if s.MinThicknessMM > 0 {
				facts = append(facts, fmt.Sprintf("最小壁厚 %.2f mm", s.MinThicknessMM))
			}
			reportAvailable = job.Status == "done"
		}
		out = append(out, WorkRecord{
			Key: "print-risk:" + job.ID, Module: "print-risk", ModuleLabel: "打印风险分析",
			ID: job.ID, SourceName: job.SourceName, FormatKey: job.FormatKey, FormatLabel: job.FormatLabel,
			Size: job.Size, Status: status, StatusLabel: label, Progress: intPtrCopy(job.Progress),
			Stage: job.Stage, CreatedAt: job.CreatedAt, FinishedAt: int64PtrCopy(job.FinishedAt),
			Error: cloneJobError(job.Error), Facts: facts, ReportAvailable: reportAvailable,
		})
	}
	return out
}

// WorkRecords 返回「CNC 制造分析」模块的全部分析记录。
func (m *CNCManager) WorkRecords() []WorkRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]WorkRecord, 0, len(m.order))
	for _, id := range m.order {
		job := m.jobs[id]
		if job == nil {
			continue
		}
		status, label := normalizeWorkStatus(job.Status)
		facts := make([]string, 0, 4)
		reportAvailable := false
		if job.Result != nil {
			s := job.Result.Summary
			facts = append(facts, fmt.Sprintf("高风险 %d · 中风险 %d", s.HighRiskCount, s.MediumRiskCount))
			facts = append(facts, fmt.Sprintf("可加工性评分 %d 分", s.Score))
			facts = append(facts, fmt.Sprintf("孔 %d · 尖角 %d", s.HoleCount, s.SharpCornerCount))
			reportAvailable = job.Status == "done"
		}
		out = append(out, WorkRecord{
			Key: "cnc:" + job.ID, Module: "cnc", ModuleLabel: "CNC 制造分析",
			ID: job.ID, SourceName: job.SourceName, FormatKey: job.FormatKey, FormatLabel: job.FormatLabel,
			Size: job.Size, Status: status, StatusLabel: label, Progress: intPtrCopy(job.Progress),
			Stage: job.Stage, CreatedAt: job.CreatedAt, FinishedAt: int64PtrCopy(job.FinishedAt),
			Error: cloneJobError(job.Error), Facts: facts, ReportAvailable: reportAvailable,
		})
	}
	return out
}

// formatFactNumberText 把整数加上千分位逗号（不依赖 locale）。
func formatFactNumberText(n int64) string {
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	pre := len(s) % 3
	if pre > 0 {
		b.WriteString(s[:pre])
		if len(s) > pre {
			b.WriteByte(',')
		}
	}
	for i := pre; i < len(s); i += 3 {
		b.WriteString(s[i : i+3])
		if i+3 < len(s) {
			b.WriteByte(',')
		}
	}
	return b.String()
}

func intPtrCopy(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func int64PtrCopy(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneJobError(e *JobError) *JobError {
	if e == nil {
		return nil
	}
	cp := *e
	return &cp
}

// handleWorkRecords 返回四个模块的统一工作记录列表（按创建时间倒序）。
func (a *App) handleWorkRecords(w http.ResponseWriter, r *http.Request) {
	records := make([]WorkRecord, 0, 32)
	records = append(records, a.Manager.WorkRecords()...)
	records = append(records, a.Split.WorkRecords()...)
	records = append(records, a.PrintRisk.WorkRecords()...)
	records = append(records, a.CNC.WorkRecords()...)
	sort.SliceStable(records, func(i, j int) bool {
		if records[i].CreatedAt != records[j].CreatedAt {
			return records[i].CreatedAt > records[j].CreatedAt
		}
		return records[i].Key < records[j].Key
	})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"ok": true, "records": records})
}

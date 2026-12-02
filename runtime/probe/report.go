// Package probe —— 统一结构化报告导出（架构整改阶段 5，P2-1）。
//
// 统一 report/ 目录结构：
//
//	report/
//	├── summary.json           汇总（五态统计 + 各条目链接）
//	├── summary.html           人类可读汇总（自包含，无外部依赖）
//	└── cases/
//	    └── <case>.json        每条用例的完整结构化结果（原样保留）
//
// 设计原则（诚实）：
//   - 五态 PASS/FAIL/SKIP/UNSUPPORTED/NOT_RUN，Unsupported/Skip 绝不聚合为 Pass；
//   - AddResult 归一化状态：未知/空状态一律 NOT_RUN，避免"缺字段=通过"；
//   - 报告生成器 backend-agnostic：只消费传入的 JSON 结果对象，不 import 后端。
package probe

import (
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ReportStatus 统一报告五态。
type ReportStatus string

const (
	ReportPASS         ReportStatus = "PASS"
	ReportFAIL         ReportStatus = "FAIL"
	ReportSKIP         ReportStatus = "SKIP"
	ReportUNSUPPORTED  ReportStatus = "UNSUPPORTED"
	ReportNOTRUN       ReportStatus = "NOT_RUN"
)

// ReportEntry 是一条用例结果（分应用/分后端由 case 名体现，如 dashboard/gpu）。
type ReportEntry struct {
	Case    string          `json:"case"`              // 唯一用例名（含后端维度）
	Kind    string          `json:"kind,omitempty"`    // module|app-run|conformance|stress|fuzz|...
	Status  ReportStatus    `json:"status"`
	Reason  string          `json:"reason,omitempty"`
	Detail  json.RawMessage `json:"detail,omitempty"` // 原始结果对象（apps run / conformance report 等）
	File    string          `json:"file,omitempty"`   // cases/ 下的相对文件名
}

// ReportSummary 是五态统计 + 聚合结论。
type ReportSummary struct {
	Total       int          `json:"total"`
	Pass        int          `json:"pass"`
	Fail        int          `json:"fail"`
	Skip        int          `json:"skip"`
	Unsupported int          `json:"unsupported"`
	NotRun      int          `json:"not_run"`
	Overall     ReportStatus `json:"overall"`
}

// Report 是完整报告对象。
type Report struct {
	Title     string        `json:"title"`
	Generated string        `json:"generated"`
	Summary   ReportSummary `json:"summary"`
	Entries   []ReportEntry `json:"entries"`
}

// NormalizeStatus 把任意状态字符串归一化为五态之一，未知/空→NOT_RUN（不默认 Pass）。
func NormalizeStatus(s string) ReportStatus {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "PASS", "OK", "TRUE":
		return ReportPASS
	case "FAIL", "ERROR", "FALSE":
		return ReportFAIL
	case "SKIP":
		return ReportSKIP
	case "UNSUPPORTED":
		return ReportUNSUPPORTED
	default:
		return ReportNOTRUN
	}
}

// AddResult 从一条（case 名, 状态, 原始 JSON）追加报告条目，返回归一化后的状态。
// statusRaw 支持直接传五态字符串，也支持 {"status":"..."} 对象。
func (r *Report) AddResult(caseName, kind, statusRaw string, detail json.RawMessage) ReportStatus {
	st := statusFromRaw(statusRaw, detail)
	r.Entries = append(r.Entries, ReportEntry{
		Case: caseName, Kind: kind, Status: st, Detail: detail,
	})
	return st
}

func statusFromRaw(raw string, detail json.RawMessage) ReportStatus {
	st := NormalizeStatus(raw)
	trimmed := strings.TrimSpace(raw)
	// raw 明确是某个五态（含 NOT_RUN）时直接采用，避免被 detail 覆盖。
	known := trimmed == "PASS" || trimmed == "FAIL" || trimmed == "SKIP" ||
		trimmed == "UNSUPPORTED" || trimmed == "NOT_RUN" || trimmed == "OK" ||
		trimmed == "ERROR" || trimmed == "TRUE" || trimmed == "FALSE"
	if known {
		return st
	}
	// raw 为空或未知：尝试从 detail.status 读取（apps run / conformance 都带此字段）。
	var obj struct {
		Status string `json:"status"`
	}
	if len(detail) > 0 && json.Unmarshal(detail, &obj) == nil && obj.Status != "" {
		return NormalizeStatus(obj.Status)
	}
	return ReportNOTRUN
}

// ComputeSummary 计算五态统计与聚合结论。聚合取最坏：
// FAIL > UNSUPPORTED > SKIP > NOT_RUN > PASS（Unsupported 不并入 Pass）。
func (r *Report) ComputeSummary() {
	s := ReportSummary{}
	order := map[ReportStatus]int{ReportFAIL: 5, ReportUNSUPPORTED: 4, ReportSKIP: 3, ReportNOTRUN: 2, ReportPASS: 1}
	worst := ReportPASS
	for _, e := range r.Entries {
		s.Total++
		switch e.Status {
		case ReportPASS:
			s.Pass++
		case ReportFAIL:
			s.Fail++
		case ReportSKIP:
			s.Skip++
		case ReportUNSUPPORTED:
			s.Unsupported++
		default:
			s.NotRun++
		}
		if order[e.Status] > order[worst] {
			worst = e.Status
		}
	}
	if s.Total == 0 {
		worst = ReportNOTRUN
	}
	s.Overall = worst
	r.Summary = s
}

// Export 把报告写入 outDir：summary.json / summary.html / cases/<case>.json。
// 返回 summary.json 路径。文件名对 case 做安全化，避免路径穿越。
func (r *Report) Export(outDir string) (string, error) {
	r.ComputeSummary()
	if err := os.MkdirAll(filepath.Join(outDir, "cases"), 0755); err != nil {
		return "", fmt.Errorf("probe: 创建报告目录: %w", err)
	}
	used := map[string]int{}
	for i := range r.Entries {
		e := &r.Entries[i]
		base := safeFilename(e.Case)
		n := used[base]
		used[base] = n + 1
		name := base
		if n > 0 {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		e.File = "cases/" + name + ".json"
		body := e.Detail
		if len(body) == 0 {
			body, _ = json.MarshalIndent(e, "", "  ")
		}
		if err := os.WriteFile(filepath.Join(outDir, e.File), append(body, '\n'), 0644); err != nil {
			return "", fmt.Errorf("probe: 写入用例报告 %s: %w", e.File, err)
		}
	}
	summaryPath := filepath.Join(outDir, "summary.json")
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(summaryPath, append(data, '\n'), 0644); err != nil {
		return "", err
	}
	htmlPath := filepath.Join(outDir, "summary.html")
	if err := os.WriteFile(htmlPath, []byte(r.renderHTML()), 0644); err != nil {
		return "", err
	}
	return summaryPath, nil
}

func safeFilename(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	out := b.String()
	if out == "" {
		out = "case"
	}
	return out
}

func (r *Report) renderHTML() string {
	s := r.Summary
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html lang=\"zh-CN\"><head><meta charset=\"utf-8\">\n")
	b.WriteString("<title>" + html.EscapeString(r.Title) + "</title>\n")
	b.WriteString(`<style>body{font-family:system-ui,-apple-system,"Segoe UI",sans-serif;margin:2rem;color:#1f2937;background:#f9fafb}h1{font-size:1.5rem}.card{background:#fff;border:1px solid #e5e7eb;border-radius:8px;padding:1rem 1.5rem;margin-bottom:1rem}table{border-collapse:collapse;width:100%;background:#fff}th,td{border:1px solid #e5e7eb;padding:.5rem .75rem;text-align:left}th{background:#f3f4f6}.PASS{color:#b91c1c;font-weight:600}.FAIL{color:#15803d;font-weight:600}.UNSUPPORTED{color:#b45309;font-weight:600}.SKIP{color:#6b7280}.NOT_RUN{color:#9ca3af}.badge{display:inline-block;padding:.2rem .6rem;border-radius:4px;font-weight:700}code{font-size:.9em;color:#374151}</style>`)
	b.WriteString("</head><body>\n")
	b.WriteString("<h1>" + html.EscapeString(r.Title) + "</h1>\n")
	b.WriteString("<div class=\"card\">生成时间: " + html.EscapeString(r.Generated) +
		" ｜ 总体: <span class=\"badge " + string(s.Overall) + "\">" + string(s.Overall) + "</span></div>\n")
	b.WriteString("<div class=\"card\"><strong>五态统计</strong><p>")
	b.WriteString(fmt.Sprintf("PASS=%d ｜ FAIL=%d ｜ SKIP=%d ｜ UNSUPPORTED=%d ｜ NOT_RUN=%d ｜ 合计=%d",
		s.Pass, s.Fail, s.Skip, s.Unsupported, s.NotRun, s.Total))
	b.WriteString("</p><small>UNSUPPORTED/SKIP 不计入 PASS；总体取最坏状态。</small></div>\n")
	b.WriteString("<table><thead><tr><th>用例</th><th>类型</th><th>状态</th><th>原因</th><th>明细</th></tr></thead><tbody>\n")
	entries := append([]ReportEntry(nil), r.Entries...)
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Case < entries[j].Case })
	for _, e := range entries {
		b.WriteString("<tr>")
		b.WriteString("<td>" + html.EscapeString(e.Case) + "</td>")
		b.WriteString("<td>" + html.EscapeString(e.Kind) + "</td>")
		b.WriteString("<td><span class=\"" + string(e.Status) + "\">" + string(e.Status) + "</span></td>")
		b.WriteString("<td>" + html.EscapeString(e.Reason) + "</td>")
		if e.File != "" {
			b.WriteString("<td><code>" + html.EscapeString(e.File) + "</code></td>")
		} else {
			b.WriteString("<td></td>")
		}
		b.WriteString("</tr>\n")
	}
	b.WriteString("</tbody></table>\n</body></html>\n")
	return b.String()
}

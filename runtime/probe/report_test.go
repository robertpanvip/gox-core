package probe

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeStatus(t *testing.T) {
	cases := map[string]ReportStatus{
		"PASS": ReportPASS, "ok": ReportPASS, "FAIL": ReportFAIL,
		"unsupported": ReportUNSUPPORTED, "SKIP": ReportSKIP, "": ReportNOTRUN,
		"garbage": ReportNOTRUN,
	}
	for in, want := range cases {
		if got := NormalizeStatus(in); got != want {
			t.Errorf("NormalizeStatus(%q)=%s, want %s", in, got, want)
		}
	}
}

func TestReportUnsupportedNotAggregatedAsPass(t *testing.T) {
	r := &Report{Title: "t"}
	r.AddResult("dashboard/gpu", "app-run", "PASS", nil)
	r.AddResult("dashboard/web", "app-run", "UNSUPPORTED", nil)
	r.AddResult("rust-vs-gpui", "conformance", "PASS", nil)
	r.ComputeSummary()
	if r.Summary.Overall != ReportUNSUPPORTED {
		t.Fatalf("含 UNSUPPORTED 时总体应为 UNSUPPORTED, got %s", r.Summary.Overall)
	}
	if r.Summary.Pass != 2 || r.Summary.Unsupported != 1 {
		t.Fatalf("统计错误: %+v", r.Summary)
	}
}

func TestReportStatusFromDetail(t *testing.T) {
	r := &Report{Title: "t"}
	detail := json.RawMessage(`{"status":"UNSUPPORTED","error":"web 未实现 AppDriver"}`)
	st := r.AddResult("dashboard/web", "app-run", "", detail)
	if st != ReportUNSUPPORTED {
		t.Fatalf("应从 detail.status 读取, got %s", st)
	}
}

func TestReportFailWorst(t *testing.T) {
	r := &Report{Title: "t"}
	r.AddResult("a", "", "UNSUPPORTED", nil)
	r.AddResult("b", "", "SKIP", nil)
	r.AddResult("c", "", "FAIL", nil)
	r.ComputeSummary()
	if r.Summary.Overall != ReportFAIL {
		t.Fatalf("FAIL 应为最坏, got %s", r.Summary.Overall)
	}
}

func TestReportExport(t *testing.T) {
	r := &Report{Title: "跨仓库报告", Generated: "2026-12-02T00:00:00Z"}
	r.AddResult("dashboard/gpu", "app-run", "PASS", json.RawMessage(`{"app":"dashboard","status":"PASS"}`))
	r.AddResult("dashboard/web", "app-run", "UNSUPPORTED", json.RawMessage(`{"app":"dashboard","status":"UNSUPPORTED"}`))
	r.AddResult("../../evil path", "", "PASS", nil) // 路径穿越应被安全化
	dir := t.TempDir()
	summary, err := r.Export(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(summary)
	if err != nil {
		t.Fatal(err)
	}
	var back Report
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Summary.Overall != ReportUNSUPPORTED || back.Summary.Total != 3 {
		t.Fatalf("导出汇总错误: %+v", back.Summary)
	}
	// 每个用例都有 cases/ 明细
	for _, e := range back.Entries {
		if _, err := os.Stat(filepath.Join(dir, e.File)); err != nil {
			t.Errorf("用例明细缺失 %s: %v", e.File, err)
		}
	}
	//  evil 路径被安全化，不应在 dir 外创建文件
	if _, err := os.Stat(filepath.Join(dir, "cases", ".._.._evil_path.json")); err != nil {
		t.Errorf("路径穿越未安全化: %v", err)
	}
	// HTML 存在且含五态
	htmlRaw, _ := os.ReadFile(filepath.Join(dir, "summary.html"))
	if !strings.Contains(string(htmlRaw), "UNSUPPORTED") || !strings.Contains(string(htmlRaw), "五态统计") {
		t.Fatal("HTML 汇总内容不完整")
	}
}

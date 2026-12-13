package syntaxapi_test

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// 仅验证 syntaxapi 词法器侧的未闭合诊断形态（迁移对拍测试已随 syntax 包删除）。
func TestScanUnterminated(t *testing.T) {
	cases := []struct {
		src      string
		wantCode string
	}{
		{"var x = /* oops", "unterminated-comment"},
		{"var x = \"oops\n", "unterminated-string"},
		{"var x = `oops", "unterminated-string"},
	}
	for _, c := range cases {
		diags := syntaxapi.ScanUnterminated(c.src)
		if len(diags) == 0 {
			t.Fatalf("%q: 期望诊断 %s, 实得空", c.src, c.wantCode)
		}
		if diags[0].Code != c.wantCode {
			t.Errorf("%q: code=%q want %q", c.src, diags[0].Code, c.wantCode)
		}
	}
}

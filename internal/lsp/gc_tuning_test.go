package lsp

import "testing"

// TestLSPGCPercent 固化 GC 调优的取舍：未设 GOGC 时取甜点值 400，
// 用户显式设置（含 off/任意值）时不干预。
func TestLSPGCPercent(t *testing.T) {
	cases := []struct {
		env  string
		want int
	}{
		{"", defaultLSPGCPercent},
		{"100", -1},
		{"off", -1},
		{"400", -1},
		{"50", -1},
	}
	for _, c := range cases {
		if got := lspGCPercent(c.env); got != c.want {
			t.Errorf("lspGCPercent(%q) = %d, want %d", c.env, got, c.want)
		}
	}
}

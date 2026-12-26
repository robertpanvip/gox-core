package compiler

// signal 前缀大小写无关回归测试：官方语法糖前缀 `Signal.` / `signal.` 均可书写。
//
// 历史上只认大写 `Signal.` 占位包名；现放开小写 `signal.` 同义（用户口径：
// 「允许写小写的 signal」）。三类限制点同步放开并在此锁定：
//   1. emit_external —— 占位前缀 rename（未导入时统一写注入别名 Signal）；
//   2. scope.isComputedBinding —— `x = signal.computed(...)` 派生信号登记为 sig；
//   3. diagnose_more.collectRawSignalAPI —— 小写前缀写底层大写 API 仍被拦截。

import (
	"strings"
	"testing"
)

const signalModule = "github.com/robertpanvip/gox-core/runtime/signal"

func TestSignalSugarPrefixCaseInsensitive(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "大写占位前缀（基线不变）",
			src:  "package p\nsig n = 0\nfunc f() int { x := Signal.computed(() => n)\nreturn x() }\n",
			want: "x := Signal.Computed(func() int {return n()})",
		},
		{
			name: "小写占位前缀未导入",
			src:  "package p\nsig n = 0\nfunc f() int { x := signal.computed(() => n)\nreturn x() }\n",
			want: "x := Signal.Computed(func() int {return n()})",
		},
		{
			name: "小写前缀已导入-别名保持",
			src:  "package p\nimport signal \"" + signalModule + "\"\nsig n = 0\nfunc f() int { x := signal.computed(() => n)\nreturn x() }\n",
			want: "x := signal.Computed(func() int {return n()})",
		},
		{
			name: "小写前缀effect未导入",
			src:  "package p\nsig n = 0\nfunc f() { signal.effect(() => { _ = n }) }\n",
			want: "Signal.Effect(func() { _ = n() })",
		},
		{
			name: "小写前缀自定义别名rename",
			src:  "package p\nimport sr \"" + signalModule + "\"\nsig n = 0\nfunc f() { signal.effect(() => { _ = n }) }\n",
			want: "sr.Effect(func() { _ = n() })",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := GenerateGoFromTree(Parse(tc.src))
			if !strings.Contains(got, tc.want) {
				t.Errorf("生成结果不含 %q:\n%s", tc.want, got)
			}
		})
	}
}

// TestSignalSugarPrefixComputedBinding 小写前缀 computed 声明登记为派生信号：
// 裸读补 ()、读值与写语义与大写前缀一致。
func TestSignalSugarPrefixComputedBinding(t *testing.T) {
	src := "package p\nsig n = 0\nlet x = signal.computed(() => n)\nfunc f() int { return x }\n"
	got := GenerateGoFromTree(Parse(src))
	if !strings.Contains(got, "return x()") {
		t.Errorf("派生信号裸读未补 ():\n%s", got)
	}
}

// TestSignalSugarPrefixRawAPIDiagBlocked 小写前缀手写底层大写 API 仍被诊断拦截。
func TestSignalSugarPrefixRawAPIDiagBlocked(t *testing.T) {
	cases := []string{
		"package p\nfunc f() { _ = signal.New(1) }\n",
		"package p\nimport signal \"" + signalModule + "\"\nfunc f() { _ = signal.Effect(nil) }\n",
	}
	for i, src := range cases {
		diags := Diagnose(Parse(src))
		blocked := false
		for _, d := range diags {
			if d.Code == "no-raw-signal-api" {
				blocked = true
			}
		}
		if !blocked {
			t.Errorf("case %d: 小写前缀底层 API 未被拦截:\n%s", i, src)
		}
	}
}

// TestSignalSugarPrefixOtherPackageUnaffected 名为 signal 的【其它包】import 不被
// 误伤口径影响：base 仍按普通外部包处理（成员机械大写），不被 rename 成 Signal。
func TestSignalSugarPrefixOtherPackageUnaffected(t *testing.T) {
	src := "package p\nimport \"example.com/app/signal\"\nfunc f() string { return signal.tag }\n"
	got := GenerateGoFromTree(Parse(src))
	if !strings.Contains(got, "signal.tag") {
		// 其它包的 signal.xxx 不按语法糖占位符 rename；成员照常 external 大写。
		if !strings.Contains(got, "signal.Tag") {
			t.Errorf("其它包 signal 前缀输出异常:\n%s", got)
		}
	}
}

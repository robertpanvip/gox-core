package compiler

import (
	"strings"
	"testing"
)

// 同名字段/方法约束（GX 语言纪律）：
// 同一 struct 内，字段名与方法名（源码书写名，大小写敏感）完全相同，且字段
// 本身是「函数类型」时禁止——因为调用点 s.name(...) 无法区分「调用同名字段
// 函数」与「调用同名方法」。若字段是普通值（如 string），s.name 读字段、
// s.name() 调方法，靠括号天然区分，允许同名。
const diagFieldMethodCollision = "field-method-call-ambiguity"

func collisionDiags(res *Result) []GXDiagnostic {
	var out []GXDiagnostic
	if res == nil || res.Analysis == nil {
		return out
	}
	for _, d := range res.Analysis.Diagnostics() {
		if d.Code == diagFieldMethodCollision {
			out = append(out, d)
		}
	}
	return out
}

// 函数字段 + 同名方法（都是函数）→ 必须报诊断。
func TestFieldMethodCollisionFuncField(t *testing.T) {
	src := `package main

type T struct {
	onOutput func(string)
}

pub func (s *T) onOutput(fn func(string)) {
	s.onOutput = fn
}
`
	res, err := Compile("collide.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	got := collisionDiags(res)
	if len(got) == 0 {
		t.Fatalf("函数字段+同名方法应报 %s 诊断, got %v", diagFieldMethodCollision, res.Analysis.Diagnostics())
	}
	d := got[0]
	if d.Pos.Line < 1 || d.Pos.Col < 1 {
		t.Errorf("诊断应带 1 基 GX 坐标, got %+v", d.Pos)
	}
	if !strings.Contains(d.Message, "onOutput") {
		t.Errorf("诊断应含冲突名 onOutput, got %s", d.Message)
	}
}

// 非函数字段(string) + 同名方法 → 不报（s.name 读字段 / s.name() 调方法，靠括号区分）。
func TestFieldMethodNonFuncFieldOK(t *testing.T) {
	src := `package main

type T struct {
	name string
}

pub func (s *T) name() string {
	return s.name
}
`
	res, err := Compile("ok.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	if got := collisionDiags(res); len(got) != 0 {
		t.Fatalf("非函数字段+同名方法不应报诊断, got %v", got)
	}
}

// 字段 onOutput + 方法 OnOutput（大小写不同）→ 不报诊断。
func TestFieldMethodCollisionDifferentCaseOK(t *testing.T) {
	src := `package main

type TerminalState struct {
	onOutput func(string)
}

pub func (s *TerminalState) OnOutput(fn func(string)) {
	s.onOutput = fn
}
`
	res, err := Compile("ok.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	if got := collisionDiags(res); len(got) != 0 {
		t.Fatalf("大小写不同的字段/方法不应报诊断, got %v", got)
	}
}

// 字段与方法不同名 → 不报诊断。
func TestFieldMethodCollisionDifferentNameOK(t *testing.T) {
	src := `package main

type T struct {
	entryBuf []string
}

pub func (s *T) entries() []string { return s.entryBuf }
`
	res, err := Compile("ok.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	if got := collisionDiags(res); len(got) != 0 {
		t.Fatalf("不同名字段/方法不应报诊断, got %v", got)
	}
}

// 按 receiver 类型配对：A.value 是普通 int 字段无方法；B.value 是函数字段且有同名方法 → 只报 B 一条。
func TestFieldMethodCollisionPerReceiverType(t *testing.T) {
	src := `package main

type A struct { value int }
type B struct { value func() }

func (b *B) value() {}
`
	res, err := Compile("recv.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	got := collisionDiags(res)
	if len(got) != 1 {
		t.Fatalf("B.value 函数字段+同名方法应恰好报 1 条, A 不报, got %v", got)
	}
	if !strings.Contains(got[0].Message, "B") {
		t.Errorf("诊断应含类型名 B, got %s", got[0].Message)
	}
}

// 值接收者 + 函数字段同名 → 报 1 条。
func TestFieldMethodCollisionValueReceiver(t *testing.T) {
	src := `package main

type T struct { name func() string }

func (s T) name() string { return s.name() }
`
	res, err := Compile("val.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	if got := collisionDiags(res); len(got) != 1 {
		t.Fatalf("值接收者函数字段+同名方法应报 1 条, got %v", got)
	}
}

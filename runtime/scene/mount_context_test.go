package scene

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/runtime/signal"
)

// 架构评审第二阶段：把散落的 bindCtx 提升为显式 MountContext，并把 For 建项 /
// Branch 命中 / Dynamic 切换三处重复的「深灌 sink + withSilent(bindLeaves+
// bindStructure)/退化 BindReactive」收敛为统一入口 mountInto。本文件固化该入口
// 的两路契约与 sink 深灌语义，防止后续重构回退。

// mountLeafTpl 构造一棵 <div>{sig}</div> 子树（一个动态子节点插槽）。
func mountLeafTpl(val signal.Signal[string]) *Instance {
	return Render(Template{Ops: []Op{
		{Code: OpElem, Arg: "div"},
		{Code: OpDynChild, Slot: 0},
		{Code: OpClose},
	}, N: 1}, func() any { return val() })
}

// TestMountIntoWithContextUpdatesLeaf 验收：有 ctx 时挂载后，signal 写入经注入的
// 包装 effect 精确更新叶子（行为与收敛前的 bindLeaves+bindStructure 一致）。
func TestMountIntoWithContextUpdatesLeaf(t *testing.T) {
	val := signal.New("a")
	sub := mountLeafTpl(val)
	root := Render(Template{Ops: []Op{{Code: OpElem, Arg: "root"}, {Code: OpClose}}})

	ctx := &MountContext{effect: signal.Effect, sink: root.changes}
	sub.mountInto(ctx, root.changes)
	if out := (TextBackend{}).Paint(sub.Root()); !strings.Contains(out, `"a"`) {
		t.Fatalf("首帧应为 a:\n%s", out)
	}

	val("b")
	if out := (TextBackend{}).Paint(sub.Root()); !strings.Contains(out, `"b"`) {
		t.Errorf("signal 写入后叶子应更新为 b:\n%s", out)
	}
}

// TestMountIntoNilContextFallsBackToBindReactive 验收：ctx == nil（纯 scene 场景）
// 退化为 BindReactive，叶子仍随 signal 更新（行为与收敛前一致）。
func TestMountIntoNilContextFallsBackToBindReactive(t *testing.T) {
	val := signal.New("x")
	sub := mountLeafTpl(val)
	sub.mountInto(nil, nil)

	if out := (TextBackend{}).Paint(sub.Root()); !strings.Contains(out, `"x"`) {
		t.Fatalf("首帧应为 x:\n%s", out)
	}
	val("y")
	if out := (TextBackend{}).Paint(sub.Root()); !strings.Contains(out, `"y"`) {
		t.Errorf("退化路径下叶子也应更新为 y:\n%s", out)
	}
}

// TestMountIntoDeepSinksChanges 验收：mountInto 深灌 sink 后，子树内变更汇入同一
// 缓冲——根实例 TakeChanges 能拿到子树的文本变更（增量后端一次取全）。
func TestMountIntoDeepSinksChanges(t *testing.T) {
	val := signal.New("a")
	sub := mountLeafTpl(val)
	root := Render(Template{Ops: []Op{{Code: OpElem, Arg: "root"}, {Code: OpClose}}})
	root.EnableChanges() // 未 enable 的 sink 会丢弃叶子变更

	ctx := &MountContext{effect: signal.Effect, sink: root.changes}
	sub.mountInto(ctx, root.changes)
	val("b") // 触发子树的 SetPart → 写变更到共享 sink

	if sub.changes != root.changes {
		t.Fatal("子实例应共享根 sink")
	}
	changes := root.TakeChanges()
	if len(changes) == 0 {
		t.Fatal("子树变更应汇入根 sink，TakeChanges 不应为空")
	}
}

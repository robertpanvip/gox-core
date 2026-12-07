package scene

import (
	"math"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/runtime/canvas"
)

// refCanvas 构造一个 Kind="canvas" 的节点，ref 回调里接住 *Element。
func refCanvas(t *testing.T) (*Instance, *Element) {
	t.Helper()
	var el *Element
	tpl := Template{Ops: []Op{
		{Code: OpElem, Arg: "canvas"},
		{Code: OpRef, Slot: 0},
		{Code: OpClose},
	}, N: 1}
	inst := Render(tpl, func() any { return func(e *Element) { el = e } })
	if el == nil {
		t.Fatal("ref 未拿到 Element")
	}
	return inst, el
}

func TestCanvasContextFillRect(t *testing.T) {
	inst, el := refCanvas(t)
	defer inst.Dispose()

	ctx := el.GetContext()
	if ctx == nil {
		t.Fatal("canvas 节点应拿到上下文")
	}
	if el.GetContext() != ctx {
		t.Fatal("同一节点 GetContext 应返回缓存的同一上下文")
	}

	ctx.SetFillStyle("#ff0000")
	ctx.FillRect(10, 20, 30, 40)

	raw, _ := el.node.Props[canvas.PropKey].(string)
	ops := canvas.Decode(raw)
	if len(ops) != 1 {
		t.Fatalf("应有 1 条指令，got %d (%s)", len(ops), raw)
	}
	if ops[0].Kind != canvas.OpRect || ops[0].X != 10 || ops[0].Y != 20 || ops[0].W != 30 || ops[0].H != 40 || ops[0].Fill != "#ff0000" {
		t.Fatalf("fillRect 指令不符: %+v", ops[0])
	}
}

func TestCanvasContextPathAndClear(t *testing.T) {
	inst, el := refCanvas(t)
	defer inst.Dispose()
	ctx := el.GetContext()

	ctx.SetStrokeStyle("blue")
	ctx.SetLineWidth(2)
	ctx.BeginPath()
	ctx.MoveTo(0, 0)
	ctx.LineTo(10, 10)
	ctx.ClosePath()
	ctx.Stroke()

	ops := canvas.Decode(el.node.Props[canvas.PropKey].(string))
	if len(ops) != 1 || ops[0].Kind != canvas.OpPath {
		t.Fatalf("应有 1 条 path 指令，got %+v", ops)
	}
	if !strings.Contains(ops[0].D, "M0 0") || !strings.Contains(ops[0].D, "L10 10") || !strings.Contains(ops[0].D, "Z") {
		t.Fatalf("path D 不符: %q", ops[0].D)
	}
	if ops[0].Stroke != "blue" || ops[0].StrokeWidth != 2 {
		t.Fatalf("path 描边样式不符: %+v", ops[0])
	}

	// BUG-2：v1 是重放模型，clearRect 应追加一条局部擦除指令而非整幅清空。
	ctx.ClearRect(2, 3, 4, 5)
	got := canvas.Decode(el.node.Props[canvas.PropKey].(string))
	if len(got) != 2 {
		t.Fatalf("clearRect 后应保留 path + clear 两条指令，got %d: %+v", len(got), got)
	}
	if got[1].Kind != canvas.OpClear || got[1].X != 2 || got[1].Y != 3 || got[1].W != 4 || got[1].H != 5 {
		t.Fatalf("clear 指令参数不符: %+v", got[1])
	}
}

func TestCanvasContextArc(t *testing.T) {
	inst, el := refCanvas(t)
	defer inst.Dispose()
	ctx := el.GetContext()

	ctx.BeginPath()
	ctx.Arc(50, 50, 20, 0, 3.14159) // 半圆 → 2 段贝塞尔
	ctx.Stroke()

	ops := canvas.Decode(el.node.Props[canvas.PropKey].(string))
	if len(ops) != 1 || ops[0].Kind != canvas.OpPath {
		t.Fatalf("arc 应产出 path 指令，got %+v", ops)
	}
	if !strings.Contains(ops[0].D, "M") || !strings.Contains(ops[0].D, "C") {
		t.Fatalf("arc 应以贝塞尔近似，got %q", ops[0].D)
	}
}

func TestCanvasContextNonCanvasAndDead(t *testing.T) {
	// 非 canvas 节点返回 nil。
	var el *Element
	tpl := Template{Ops: []Op{
		{Code: OpElem, Arg: "div"},
		{Code: OpRef, Slot: 0},
		{Code: OpClose},
	}, N: 1}
	inst := Render(tpl, func() any { return func(e *Element) { el = e } })
	if el.GetContext() != nil {
		t.Fatal("非 canvas 节点 GetContext 应为 nil")
	}
	inst.Dispose()
	if el.GetContext() != nil {
		t.Fatal("销毁后 GetContext 应为 nil")
	}
}

// drain 用测试辅助：执行本帧所有 RAF。
func drain(inst *Instance) {
	inst.DrainRAF(func(fn func()) { fn() })
}

// TestRAFQueue 验证 RAF 队列语义：登记顺序、drain 清空、hasRAF、句柄唯一。
func TestRAFQueue(t *testing.T) {
	inst, _ := refCanvas(t)
	defer inst.Dispose()

	var order []int
	h1 := inst.RequestAnimationFrame(func() { order = append(order, 1) })
	h2 := inst.RequestAnimationFrame(func() { order = append(order, 2) })
	if h1 == 0 || h2 == 0 || h1 == h2 {
		t.Fatalf("RAF 句柄应非零且互异，got %v %v", h1, h2)
	}
	if !inst.HasRAF() {
		t.Fatal("登记后 HasRAF 应为 true")
	}
	drain(inst)
	if len(order) != 2 || order[0] != 1 || order[1] != 2 {
		t.Fatalf("RAF 应按登记顺序执行，got %v", order)
	}
	if inst.HasRAF() {
		t.Fatal("drain 后 HasRAF 应为 false")
	}
}

// TestElementRAF 验证 el.requestAnimationFrame 入队并写入同一 sink。
func TestElementRAF(t *testing.T) {
	inst, el := refCanvas(t)
	defer inst.Dispose()

	called := false
	if h := el.RequestAnimationFrame(func() { called = true }); h == 0 {
		t.Fatal("el.RequestAnimationFrame 应返回有效句柄")
	}
	if !inst.HasRAF() {
		t.Fatal("el.RequestAnimationFrame 应入队")
	}
	drain(inst)
	if !called {
		t.Fatal("RAF 回调未执行")
	}
}

// TestRAFCancel 验证取消：pending 中取消后不执行，其它回调照常。
func TestRAFCancel(t *testing.T) {
	inst, _ := refCanvas(t)
	defer inst.Dispose()

	var ran []int
	inst.RequestAnimationFrame(func() { ran = append(ran, 1) })
	h2 := inst.RequestAnimationFrame(func() { ran = append(ran, 2) })
	inst.RequestAnimationFrame(func() { ran = append(ran, 3) })
	inst.CancelAnimationFrame(h2)

	drain(inst)
	if len(ran) != 2 || ran[0] != 1 || ran[1] != 3 {
		t.Fatalf("取消的回调不应执行，got %v", ran)
	}
}

// TestRAFCancelSemantics 验证取消幂等、未知句柄、已执行句柄 no-op、
// 以及同批里取消尚未执行的回调。
func TestRAFCancelSemantics(t *testing.T) {
	inst, _ := refCanvas(t)
	defer inst.Dispose()

	// 未知句柄 / 0 句柄取消是 no-op。
	inst.CancelAnimationFrame(0)
	inst.CancelAnimationFrame(RAFHandle(999999))

	// 场景 A：同批里前一个回调取消后一个尚未执行的回调。
	{
		inst, _ := refCanvas(t)
		var ran []int
		var h2SameBatch RAFHandle
		inst.RequestAnimationFrame(func() {
			ran = append(ran, 1)
			inst.CancelAnimationFrame(h2SameBatch) // 取消同批未执行的回调
		})
		h2SameBatch = inst.RequestAnimationFrame(func() { ran = append(ran, 2) })
		drain(inst)
		if len(ran) != 1 || ran[0] != 1 {
			t.Fatalf("同批取消应跳过第二个回调，got %v", ran)
		}
		inst.Dispose()
	}
	// 场景 B：drain 前取消 + 重复取消幂等。
	{
		inst, _ := refCanvas(t)
		called := 0
		h := inst.RequestAnimationFrame(func() { called++ })
		inst.CancelAnimationFrame(h)
		inst.CancelAnimationFrame(h) // 幂等
		drain(inst)
		if called != 0 {
			t.Fatalf("取消后不应执行，got %d", called)
		}
		inst.Dispose()
	}
}

// TestRAFCancelRunningNoop 验证回调开始执行后再取消为 no-op（浏览器语义）。
func TestRAFCancelRunningNoop(t *testing.T) {
	inst, _ := refCanvas(t)
	defer inst.Dispose()

	var hSelf RAFHandle
	calls := 0
	hSelf = inst.RequestAnimationFrame(func() {
		calls++
		inst.CancelAnimationFrame(hSelf) // 正在执行，取消应无效于当前次
	})
	drain(inst)
	if calls != 1 {
		t.Fatalf("当前次回调应完整执行，got %d", calls)
	}
	// 该句柄已被消费，再次 drain 无回调。
	drain(inst)
	if calls != 1 {
		t.Fatalf("已消费的回调不应再次执行，got %d", calls)
	}
}

// TestRAFCancelOnDispose 验证 Dispose 丢弃所有待执行回调。
func TestRAFCancelOnDispose(t *testing.T) {
	inst, el := refCanvas(t)
	called := false
	el.RequestAnimationFrame(func() { called = true })
	inst.Dispose()
	drain(inst)
	if called {
		t.Fatal("Dispose 后 RAF 回调不应执行")
	}
}

// TestElementCancel 验证 el.cancelAnimationFrame 经同一 sink 生效。
func TestElementCancel(t *testing.T) {
	inst, el := refCanvas(t)
	defer inst.Dispose()

	called := false
	h := el.RequestAnimationFrame(func() { called = true })
	el.CancelAnimationFrame(h)
	drain(inst)
	if called {
		t.Fatal("el.cancelAnimationFrame 应取消回调")
	}
}

// ---- 位图语义（v2）与 Web API 对齐测试 ----

func TestCanvasContextTransform(t *testing.T) {
	inst, el := refCanvas(t)
	defer inst.Dispose()
	ctx := el.GetContext()

	ctx.SetFillStyle("#f00")
	ctx.Save()
	ctx.Translate(10, 20)
	ctx.Scale(2, 2)
	ctx.FillRect(1, 2, 3, 4)
	ctx.Restore()
	ctx.FillRect(1, 2, 3, 4)

	raw, _ := el.node.Props[canvas.BitmapPropKey].(string)
	cmds := canvas.DecodeBitmap(raw)
	if len(cmds) != 2 {
		t.Fatalf("应有 2 条位图命令，got %d (%s)", len(cmds), raw)
	}
	// 第一条：translate(10,20) ∘ scale(2,2) → x'=2x+10, y'=2y+20
	m := cmds[0].M
	if m.A != 2 || m.D != 2 || m.E != 10 || m.F != 20 {
		t.Fatalf("变换矩阵不符: %+v", m)
	}
	// 第二条：restore 后应为单位矩阵
	m2 := cmds[1].M
	if m2.A != 1 || m2.D != 1 || m2.E != 0 || m2.F != 0 {
		t.Fatalf("restore 后应为单位矩阵，got %+v", m2)
	}
}

func TestCanvasContextRotate(t *testing.T) {
	inst, el := refCanvas(t)
	defer inst.Dispose()
	ctx := el.GetContext()

	ctx.Rotate(float32(math.Pi / 2)) // 90°
	ctx.FillRect(0, 0, 1, 1)

	cmds := canvas.DecodeBitmap(el.node.Props[canvas.BitmapPropKey].(string))
	if len(cmds) != 1 {
		t.Fatalf("应有 1 条命令，got %d", len(cmds))
	}
	m := cmds[0].M
	// cos(90°)≈0, sin(90°)≈1 → A≈0,B≈1,C≈-1,D≈0
	if math.Abs(float64(m.A)) > 1e-6 || math.Abs(float64(m.B)-1) > 1e-6 ||
		math.Abs(float64(m.C)+1) > 1e-6 || math.Abs(float64(m.D)) > 1e-6 {
		t.Fatalf("rotate(90°) 矩阵不符: %+v", m)
	}
}

func TestCanvasContextGlobalAlphaAndComposite(t *testing.T) {
	inst, el := refCanvas(t)
	defer inst.Dispose()
	ctx := el.GetContext()

	ctx.SetGlobalAlpha(0.5)
	ctx.SetGlobalCompositeOperation("multiply")
	ctx.SetFillStyle("#0f0")
	ctx.FillRect(0, 0, 10, 10)

	cmds := canvas.DecodeBitmap(el.node.Props[canvas.BitmapPropKey].(string))
	if len(cmds) != 1 {
		t.Fatalf("应有 1 条命令，got %d", len(cmds))
	}
	if cmds[0].Alpha != 0.5 || cmds[0].Composite != "multiply" {
		t.Fatalf("alpha/composite 快照不符: alpha=%v composite=%q", cmds[0].Alpha, cmds[0].Composite)
	}
}

func TestCanvasContextClearRectIsLocalInV2(t *testing.T) {
	inst, el := refCanvas(t)
	defer inst.Dispose()
	ctx := el.GetContext()

	ctx.SetFillStyle("#f00")
	ctx.FillRect(0, 0, 10, 10)
	ctx.ClearRect(2, 3, 4, 5) // 局部擦除：v1 追加 OpClear、v2 追加 CmdClearRect，均保留此前绘制

	// v2：clearRect 作为独立命令追加，带坐标
	cmds := canvas.DecodeBitmap(el.node.Props[canvas.BitmapPropKey].(string))
	if len(cmds) != 2 {
		t.Fatalf("v2 应有 2 条命令（fillRect + clearRect），got %d", len(cmds))
	}
	clr := cmds[1]
	if clr.Op != canvas.CmdClearRect || clr.X != 2 || clr.Y != 3 || clr.W != 4 || clr.H != 5 {
		t.Fatalf("clearRect 局部参数不符: %+v", clr)
	}
}

func TestCanvasContextBezierAndEllipse(t *testing.T) {
	inst, el := refCanvas(t)
	defer inst.Dispose()
	ctx := el.GetContext()

	ctx.BeginPath()
	ctx.MoveTo(0, 0)
	ctx.BezierCurveTo(10, 10, 20, 20, 30, 0)
	ctx.QuadraticCurveTo(40, -10, 50, 0)
	ctx.Ellipse(60, 0, 10, 5, 0, 0, float32(math.Pi))
	ctx.Stroke()

	ops := canvas.Decode(el.node.Props[canvas.PropKey].(string))
	if len(ops) != 1 || ops[0].Kind != canvas.OpPath {
		t.Fatalf("应有 1 条 path 指令，got %+v", ops)
	}
	d := ops[0].D
	if !strings.Contains(d, "C10 10 20 20 30 0") {
		t.Fatalf("三次贝塞尔未进入 path: %q", d)
	}
	if !strings.Contains(d, "Q40 -10 50 0") {
		t.Fatalf("二次贝塞尔未进入 path: %q", d)
	}
	if !strings.Contains(d, "C") {
		t.Fatalf("椭圆应以贝塞尔近似，got %q", d)
	}
}

func TestCanvasContextRestoreEmptyStackNoop(t *testing.T) {
	inst, el := refCanvas(t)
	defer inst.Dispose()
	ctx := el.GetContext()

	ctx.Translate(5, 5)
	ctx.Restore() // 空栈 no-op
	ctx.FillRect(0, 0, 1, 1)

	cmds := canvas.DecodeBitmap(el.node.Props[canvas.BitmapPropKey].(string))
	if len(cmds) != 1 {
		t.Fatalf("应有 1 条命令，got %d", len(cmds))
	}
	// 空栈 restore 不应改变状态，变换仍为 translate(5,5)
	m := cmds[0].M
	if m.E != 5 || m.F != 5 {
		t.Fatalf("空栈 restore 应 no-op，got %+v", m)
	}
}

// 审查 P1：Canvas 默认 fillStyle/strokeStyle 应为纯黑（Web Canvas 规范）。
// 此前留空串，Rust 端 parse_color_rgba 解析失败 → 未显式设色的 FillRect 不绘制。
func TestCanvasContextDefaultFillStrokeBlack(t *testing.T) {
	inst, el := refCanvas(t)
	defer inst.Dispose()
	ctx := el.GetContext()
	if ctx.fill != "#000000" || ctx.stroke != "#000000" {
		t.Fatalf("默认 fill/stroke 应为纯黑，got fill=%q stroke=%q", ctx.fill, ctx.stroke)
	}
	// 未显式设色直接绘制：命令应带黑色，后端才能画出内容。
	ctx.FillRect(0, 0, 10, 10)
	cmds := canvas.DecodeBitmap(el.node.Props[canvas.BitmapPropKey].(string))
	if len(cmds) != 1 || cmds[0].Fill != "#000000" {
		t.Fatalf("默认黑色未进入命令，got %+v", cmds)
	}
}

// 审查 P1：globalAlpha=0（完全透明）是合法状态，不得被 NormalizeCmd 改成 1。
func TestCanvasGlobalAlphaZeroPreserved(t *testing.T) {
	inst, el := refCanvas(t)
	defer inst.Dispose()
	ctx := el.GetContext()
	ctx.SetGlobalAlpha(0)
	ctx.FillRect(0, 0, 10, 10)
	cmds := canvas.DecodeBitmap(el.node.Props[canvas.BitmapPropKey].(string))
	if len(cmds) != 1 || cmds[0].Alpha != 0 {
		t.Fatalf("globalAlpha=0 应被保留，got %+v", cmds)
	}
}

// 审查 P1：零矩阵（SetTransform 全 0）是合法状态，不得被改成单位矩阵。
func TestCanvasZeroMatrixPreserved(t *testing.T) {
	inst, el := refCanvas(t)
	defer inst.Dispose()
	ctx := el.GetContext()
	ctx.SetTransform(0, 0, 0, 0, 0, 0)
	ctx.FillRect(0, 0, 10, 10)
	cmds := canvas.DecodeBitmap(el.node.Props[canvas.BitmapPropKey].(string))
	if len(cmds) != 1 {
		t.Fatalf("应有 1 条命令，got %d", len(cmds))
	}
	m := cmds[0].M
	if m != (canvas.Matrix{}) {
		t.Fatalf("零矩阵应被保留，got %+v", m)
	}
}

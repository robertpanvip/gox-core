package scene

// 本文件实现 ref 句柄的命令式 canvas 上下文（A 方案）。
//
// 设计要点：
//   - el.getContext() 返回一个有状态的 *CanvasContext，业务用 Web 风格命令式调用
//     fillRect / moveTo / lineTo / stroke / fill / transform / save / restore …
//     绘制，不必手写 canvas.Encode；
//   - 上下文维护完整的 CanvasRenderingContext2D 状态机：变换矩阵栈、globalAlpha、
//     globalCompositeOperation、fillStyle/strokeStyle/lineWidth、当前 path；
//   - **双写**：每次绘制同时产出
//     · v1 Props["canvas-ops"]：把变换烘焙进坐标的 Op 列表（现有三个后端零改动，
//       不会因本改动黑屏）；
//     · v2 Props["canvas-cmds"]：带完整状态快照的位图命令流（真·位图语义地基，
//       供后续后端增量纹理路径消费，支持局部擦除/混合/变换）。
//     后端按 Props 里出现哪个 key 决定路径；v2 未接入前 v1 保证行为不回退。
//   - 这是「立即模式」：ctx 状态持久保留（画了就在），与 Web canvas 位图语义一致。
//   - GX 侧按规范小写书写（el.getContext().fillRect(...)），由 transformExternal
//     机械还原为首字母大写的 Go 方法；ctx 的方法名全部大写开头。

import (
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/robertpanvip/gox-core/runtime/canvas"
)

// drawState 是 canvas 上下文的可保存状态（save/restore 的单元）。
type drawState struct {
	m         canvas.Matrix
	alpha     float32
	composite string
	fill      string
	stroke    string
	lineWidth float32
}

// CanvasContext 是一个 canvas 节点的 2D 绘制上下文（命令式、有状态）。
// 同一节点多次 el.getContext() 返回同一实例，绘制状态跨调用保留。
type CanvasContext struct {
	mu sync.Mutex

	el   *Element // 宿主元素（含 NodeID / node / sink）
	ops  []canvas.Op
	cmds []canvas.BitmapCmd
	path []string // 当前路径的 SVG 子命令（beginPath 清空）

	drawState
	stack []drawState // save/restore 状态栈
}

func newCanvasContext(el *Element) *CanvasContext {
	return &CanvasContext{
		el:        el,
		alpha:     1,
		m:         canvas.Identity(),
		composite: "source-over",
		// Canvas 规范：fillStyle/strokeStyle 默认纯黑。此前留空串，Rust 端
		// make_paint 解析空色返回 None，导致未显式设色的 ctx.FillRect 不绘制。
		fill:   "#000000",
		stroke: "#000000",
	}
}

// GetContext 返回该元素持有的 canvas 绘制上下文。非 canvas 节点 / 已销毁句柄返回 nil。
// 同一节点的上下文是缓存复用的，绘制状态连续。
//
// GX 小写写法：el.getContext()
func (e *Element) GetContext() *CanvasContext {
	if e == nil || e.dead || e.node == nil || !strings.EqualFold(e.node.Kind, "canvas") {
		return nil
	}
	if e.ctx == nil {
		e.ctx = newCanvasContext(e)
	}
	return e.ctx
}

// ---- 样式状态（Web 里是属性赋值，GX 里用 setXxx 方法）----

func (c *CanvasContext) SetFillStyle(color string) { c.mu.Lock(); c.fill = color; c.mu.Unlock() }
func (c *CanvasContext) SetStrokeStyle(color string) {
	c.mu.Lock()
	c.stroke = color
	c.mu.Unlock()
}
func (c *CanvasContext) SetLineWidth(w float32) { c.mu.Lock(); c.lineWidth = w; c.mu.Unlock() }

// SetGlobalAlpha 设置后续绘制的全局透明度（0..1）。
// GX: ctx.setGlobalAlpha(a)
func (c *CanvasContext) SetGlobalAlpha(a float32) {
	c.mu.Lock()
	c.alpha = a
	c.mu.Unlock()
}

// SetGlobalCompositeOperation 设置像素混合模式（source-over / multiply / screen / …
// 取值与 Web 一致）。后端 v2 路径消费；v1 路径忽略。
// GX: ctx.setGlobalCompositeOperation(mode)
func (c *CanvasContext) SetGlobalCompositeOperation(mode string) {
	c.mu.Lock()
	if mode == "" {
		mode = "source-over"
	}
	c.composite = mode
	c.mu.Unlock()
}

// ---- 状态栈：save / restore ----

// Save 把当前绘制状态压栈。
// GX: ctx.save()
func (c *CanvasContext) Save() {
	c.mu.Lock()
	c.stack = append(c.stack, c.drawState)
	c.mu.Unlock()
}

// Restore 从栈顶恢复绘制状态。空栈为 no-op（Web 语义）。
// GX: ctx.restore()
func (c *CanvasContext) Restore() {
	c.mu.Lock()
	if n := len(c.stack); n > 0 {
		c.drawState = c.stack[n-1]
		c.stack = c.stack[:n-1]
	}
	c.mu.Unlock()
}

// ---- 变换矩阵：transform / setTransform / translate / rotate / scale ----

// Transform 在当前变换上右乘一个仿射矩阵（a,b,c,d,e,f），与 Web 同序。
// GX: ctx.transform(a, b, c, d, e, f)
func (c *CanvasContext) Transform(a, b, cc, d, e, f float32) {
	c.mu.Lock()
	m := canvas.Matrix{A: a, B: b, C: cc, D: d, E: e, F: f}
	c.m = c.m.Mul(m)
	c.mu.Unlock()
}

// SetTransform 用给定矩阵替换当前变换。
// GX: ctx.setTransform(a, b, c, d, e, f)
func (c *CanvasContext) SetTransform(a, b, cc, d, e, f float32) {
	c.mu.Lock()
	c.m = canvas.Matrix{A: a, B: b, C: cc, D: d, E: e, F: f}
	c.mu.Unlock()
}

// ResetTransform 重置为单位变换。
// GX: ctx.resetTransform()
func (c *CanvasContext) ResetTransform() {
	c.mu.Lock()
	c.m = canvas.Identity()
	c.mu.Unlock()
}

// Translate 平移当前变换。
// GX: ctx.translate(x, y)
func (c *CanvasContext) Translate(x, y float32) {
	c.mu.Lock()
	c.m = c.m.Mul(canvas.Matrix{A: 1, D: 1, E: x, F: y})
	c.mu.Unlock()
}

// Scale 缩放当前变换。
// GX: ctx.scale(x, y)
func (c *CanvasContext) Scale(x, y float32) {
	c.mu.Lock()
	c.m = c.m.Mul(canvas.Matrix{A: x, D: y})
	c.mu.Unlock()
}

// Rotate 按弧度旋转当前变换。
// GX: ctx.rotate(angle)
func (c *CanvasContext) Rotate(angle float32) {
	c.mu.Lock()
	co, si := float32(math.Cos(float64(angle))), float32(math.Sin(float64(angle)))
	c.m = c.m.Mul(canvas.Matrix{A: co, B: si, C: -si, D: co})
	c.mu.Unlock()
}

// ---- 矩形原语 ----

// FillRect 画一个填充矩形。
// GX: ctx.fillRect(x, y, w, h)
func (c *CanvasContext) FillRect(x, y, w, h float32) {
	c.mu.Lock()
	c.ops = append(c.ops, canvas.Op{Kind: canvas.OpRect, X: x, Y: y, W: w, H: h, Fill: c.fill})
	c.cmds = append(c.cmds, canvas.NormalizeCmd(canvas.BitmapCmd{
		Op: canvas.CmdFillRect, M: c.m, Alpha: c.alpha, Composite: c.composite,
		X: x, Y: y, W: w, H: h, Fill: c.fill,
	}))
	c.mu.Unlock()
	c.flush()
}

// StrokeRect 画一个描边矩形。
func (c *CanvasContext) StrokeRect(x, y, w, h float32) {
	c.mu.Lock()
	c.ops = append(c.ops, canvas.Op{
		Kind: canvas.OpRect, X: x, Y: y, W: w, H: h,
		Stroke: c.stroke, StrokeWidth: c.lineWidth,
	})
	c.cmds = append(c.cmds, canvas.NormalizeCmd(canvas.BitmapCmd{
		Op: canvas.CmdStrokeRect, M: c.m, Alpha: c.alpha, Composite: c.composite,
		X: x, Y: y, W: w, H: h, Stroke: c.stroke, LineWidth: c.lineWidth,
	}))
	c.mu.Unlock()
	c.flush()
}

// ClearRect 局部擦除矩形区域 (x,y,w,h)。
//
// v1 路径：追加一条 OpClear 指令，而不是清空整个 ops 列表。v1 是「全量重放」
// 模型——后端每帧先清屏再按序重放，OpClear 重放到此处时擦掉该矩形，后续指令
// 继续在其上绘制。这与 Web canvas 的 clearRect 立即模式语义一致。
// v2 路径：追加 CmdClearRect，由增量位图后端做真正的局部擦除。
// 过去 v1 用 c.ops=nil 整幅清空，桌面/Web 端改背景/增量擦除会全屏闪烁，现已修复。
// GX: ctx.clearRect(x, y, w, h)
func (c *CanvasContext) ClearRect(x, y, w, h float32) {
	c.mu.Lock()
	c.ops = append(c.ops, canvas.Op{Kind: canvas.OpClear, X: x, Y: y, W: w, H: h})
	c.cmds = append(c.cmds, canvas.NormalizeCmd(canvas.BitmapCmd{
		Op: canvas.CmdClearRect, M: c.m, Alpha: c.alpha, Composite: c.composite,
		X: x, Y: y, W: w, H: h,
	}))
	c.mu.Unlock()
	c.flush()
}

// ---- 路径原语（累积成一条 SVG path，stroke/fill 时提交）----

func f(v float32) string { return strconv.FormatFloat(float64(v), 'f', -1, 32) }

// BeginPath 开始一条新路径，丢弃之前累积的路径命令（不影响已提交的图形）。
func (c *CanvasContext) BeginPath() { c.mu.Lock(); c.path = nil; c.mu.Unlock() }

// MoveTo 把当前点移到 (x,y)，对应 SVG M。
func (c *CanvasContext) MoveTo(x, y float32) {
	c.mu.Lock()
	c.path = append(c.path, "M"+f(x)+" "+f(y))
	c.mu.Unlock()
}

// LineTo 从当前点画直线到 (x,y)，对应 SVG L。
func (c *CanvasContext) LineTo(x, y float32) {
	c.mu.Lock()
	c.path = append(c.path, "L"+f(x)+" "+f(y))
	c.mu.Unlock()
}

// QuadraticCurveTo 二次贝塞尔（cpx,cpy 控制点，x,y 终点），对应 SVG Q。
// GX: ctx.quadraticCurveTo(cpx, cpy, x, y)
func (c *CanvasContext) QuadraticCurveTo(cpx, cpy, x, y float32) {
	c.mu.Lock()
	c.path = append(c.path, "Q"+f(cpx)+" "+f(cpy)+" "+f(x)+" "+f(y))
	c.mu.Unlock()
}

// BezierCurveTo 三次贝塞尔（两个控制点 + 终点），对应 SVG C。
// GX: ctx.bezierCurveTo(cp1x, cp1y, cp2x, cp2y, x, y)
func (c *CanvasContext) BezierCurveTo(cp1x, cp1y, cp2x, cp2y, x, y float32) {
	c.mu.Lock()
	c.path = append(c.path, "C"+f(cp1x)+" "+f(cp1y)+" "+f(cp2x)+" "+f(cp2y)+" "+f(x)+" "+f(y))
	c.mu.Unlock()
}

// Rect 把一个新矩形子路径追加到当前路径（Web 的 ctx.rect）。
// GX: ctx.rect(x, y, w, h)
func (c *CanvasContext) Rect(x, y, w, h float32) {
	c.mu.Lock()
	c.path = append(c.path,
		"M"+f(x)+" "+f(y),
		"L"+f(x+w)+" "+f(y),
		"L"+f(x+w)+" "+f(y+h),
		"L"+f(x)+" "+f(y+h),
		"Z",
	)
	c.mu.Unlock()
}

// ClosePath 闭合当前路径，对应 SVG Z。
func (c *CanvasContext) ClosePath() {
	c.mu.Lock()
	c.path = append(c.path, "Z")
	c.mu.Unlock()
}

// Arc 追加一段圆弧到当前路径。后端 SVG 子集无 A 命令，用三次贝塞尔分段近似。
// 若路径为空，先移到弧起点，行为与 Web canvas 一致。
func (c *CanvasContext) Arc(cx, cy, r, start, end float32) {
	cmds := arcBezier(cx, cy, r, start, end)
	c.mu.Lock()
	if len(c.path) == 0 && len(cmds) > 0 {
		c.path = append(c.path, cmds[0]) // 首段已含 M 起点
		c.path = append(c.path, cmds[1:]...)
	} else {
		c.path = append(c.path, cmds...)
	}
	c.mu.Unlock()
}

// Ellipse 追加一段椭圆弧，用两段旋转+缩放后的贝塞尔近似（简化：按 cx,cy,rx,ry，
// 忽略 rotation 参数对形状的影响，仅用于常见正椭圆场景）。
// GX: ctx.ellipse(cx, cy, rx, ry, rotation, startAngle, endAngle)
func (c *CanvasContext) Ellipse(cx, cy, rx, ry, _, start, end float32) {
	if rx <= 0 || ry <= 0 {
		return
	}
	cmds := ellipseBezier(cx, cy, rx, ry, start, end)
	c.mu.Lock()
	if len(c.path) == 0 && len(cmds) > 0 {
		c.path = append(c.path, cmds...)
	} else {
		// 椭圆作为新子路径，去掉首段的 M 改为 L 接续（近似）。
		if len(cmds) > 0 && strings.HasPrefix(cmds[0], "M") {
			cmds[0] = "L" + strings.TrimPrefix(cmds[0], "M")
		}
		c.path = append(c.path, cmds...)
	}
	c.mu.Unlock()
}

// Stroke 用当前描边样式提交路径为一条 OpPath（不清除路径，可再 fill）。
func (c *CanvasContext) Stroke() {
	c.mu.Lock()
	d := strings.Join(c.path, " ")
	if d == "" {
		c.mu.Unlock()
		return
	}
	c.ops = append(c.ops, canvas.Op{
		Kind: canvas.OpPath, D: d, Stroke: c.stroke, StrokeWidth: c.lineWidth,
	})
	c.cmds = append(c.cmds, canvas.NormalizeCmd(canvas.BitmapCmd{
		Op: canvas.CmdStroke, M: c.m, Alpha: c.alpha, Composite: c.composite,
		D: d, Stroke: c.stroke, LineWidth: c.lineWidth,
	}))
	c.mu.Unlock()
	c.flush()
}

// Fill 用当前填充样式提交路径为一条 OpPath。
func (c *CanvasContext) Fill() {
	c.mu.Lock()
	d := strings.Join(c.path, " ")
	if d == "" {
		c.mu.Unlock()
		return
	}
	c.ops = append(c.ops, canvas.Op{Kind: canvas.OpPath, D: d, Fill: c.fill})
	c.cmds = append(c.cmds, canvas.NormalizeCmd(canvas.BitmapCmd{
		Op: canvas.CmdFill, M: c.m, Alpha: c.alpha, Composite: c.composite,
		D: d, Fill: c.fill,
	}))
	c.mu.Unlock()
	c.flush()
}

// ---- 写回：指令 → Props + Change + 重绘 ----

// flush 把当前指令列表编码写回 canvas 节点的 Props（v1 ops + v2 cmds），
// 记一条 ChangeSetAttr 供增量后端，并请求宿主重绘。锁外执行，避免重入自锁。
func (c *CanvasContext) flush() {
	c.mu.Lock()
	encodedOps := canvas.Encode(c.ops)
	encodedCmds := canvas.EncodeBitmap(c.cmds)
	el := c.el
	c.mu.Unlock()
	if el == nil || el.dead || el.node == nil {
		return
	}
	if el.node.Props == nil {
		el.node.Props = map[string]any{}
	}
	el.node.Props[canvas.PropKey] = encodedOps
	el.node.Props[canvas.BitmapPropKey] = encodedCmds
	// 增量后端（Rust）走 ChangeSetAttr；Skia 直接读 host 节点 Props。
	if el.owner != nil {
		el.owner.record(ChangeSetAttr, el.node, canvas.PropKey, encodedOps)
		el.owner.record(ChangeSetAttr, el.node, canvas.BitmapPropKey, encodedCmds)
	}
	// 请求重绘；未注入宿主（纯 scene/headless）时 no-op，测试可自行 Draw。
	if el.sink != nil {
		el.sink.dirty()
	}
}

// arcBezier 用三次贝塞尔分段近似圆弧，返回 SVG 子命令。
// 每段 ≤ π/2；整圆分 4 段。kappa 是四分之一圆贝塞尔控制点系数。
func arcBezier(cx, cy, r, start, end float32) []string {
	return ellipseBezier(cx, cy, r, r, start, end)
}

// ellipseBezier 用三次贝塞尔分段近似椭圆弧。
func ellipseBezier(cx, cy, rx, ry, start, end float32) []string {
	if rx <= 0 || ry <= 0 {
		return nil
	}
	twoPi := float32(2 * math.Pi)
	sweep := end - start
	if sweep <= 0 {
		sweep += twoPi // 逆时针/反向按正向整圈处理
	}
	const kappa = 0.5522847498
	segs := int(math.Ceil(float64(sweep) / (math.Pi / 2)))
	if segs < 1 {
		segs = 1
	}
	step := sweep / float32(segs)
	out := make([]string, 0, segs+1)

	pt := func(a float32) (float32, float32) {
		return cx + rx*float32(math.Cos(float64(a))), cy + ry*float32(math.Sin(float64(a)))
	}
	sx, sy := pt(start)
	out = append(out, "M"+f(sx)+" "+f(sy))

	for i := 0; i < segs; i++ {
		a0 := start + step*float32(i)
		a1 := a0 + step
		x0, y0 := pt(a0)
		x1, y1 := pt(a1)
		t0 := a0 + float32(math.Pi/2)
		t1 := a1 - float32(math.Pi/2)
		c1x := x0 + kappa*rx*float32(math.Cos(float64(t0)))
		c1y := y0 + kappa*ry*float32(math.Sin(float64(t0)))
		c2x := x1 + kappa*rx*float32(math.Cos(float64(t1)))
		c2y := y1 + kappa*ry*float32(math.Sin(float64(t1)))
		out = append(out, "C"+f(c1x)+" "+f(c1y)+" "+f(c2x)+" "+f(c2y)+" "+f(x1)+" "+f(y1))
	}
	return out
}

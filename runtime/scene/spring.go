package scene

// spring.go —— 三端统一的「物理弹簧」动效引擎（Core 集中层）。
//
// 背景：Apple 交互动效的灵魂是 spring（质量-弹簧-阻尼二阶系统），而非固定时长的
// cubic-bezier 曲线。我们此前把 spring 令牌近似成一条 EaseSpring* cubic-bezier：
// 过冲是硬编码的、打断时速度不连续、无法表达「从当前动量续接」。本文件提供真实
// 物理模型的解析解，供 Skia / Rust / Web 三端共用同一套语义。
//
// 为什么用解析解而不是数值积分：
//   - 数值积分结果依赖步长与实现细节，三端难以逐字节一致；
//   - 解析解是纯函数 f(t)，任意时刻可直接求位置与速度，天然支持「可打断」
//     （打断瞬间取当前 pos/vel 作为新运动初值，速度连续），且不累积误差。
//
// 物理模型：m·x'' + c·x' + k·(x - target) = 0
//   ω0 = √(k/m)        固有角频率
//   ζ  = c / (2√(k·m)) 阻尼比
//   ζ<1 欠阻尼（过冲/bounce）、ζ=1 临界阻尼（最快无过冲）、ζ>1 过阻尼。
//
// 三端接入：transition 值可写 `opacity spring(snappy)` / `width spring(180,18,1)`，
// 后端解析出 SpringSpec 后用 SpringMotion.Sample 采样（见 PORTING 注释）。

import (
	"math"
	"strconv"
	"strings"
)

// SpringSpec 是物理弹簧参数（质量-弹簧-阻尼）。
type SpringSpec struct {
	Stiffness float64 // k，刚度
	Damping   float64 // c，阻尼
	Mass      float64 // m，质量，必须 > 0
}

// 三个预设对齐 apple_theme.gx 的 Spring{Smooth,Snappy,Bouncy} 令牌：
// smooth 临界阻尼无过冲（HIG bounce=0）；snappy 轻微过冲（bounce≈0.15）；
// bouncy 明显过冲（bounce≈0.3）。ω0 逐级变化以匹配 duration 感知节奏。
var springPresets = map[string]SpringSpec{
	// ζ=1：c=2√(k·m)=2√100=20
	"smooth": {Stiffness: 100, Damping: 20, Mass: 1},
	// ζ≈0.7：c=2ζ√(k·m)=2·0.7·√225=21
	"snappy": {Stiffness: 225, Damping: 21, Mass: 1},
	// ζ≈0.45：c=2·0.45·√169≈11.7
	"bouncy": {Stiffness: 169, Damping: 11.7, Mass: 1},
}

// SpringPreset 按预设名返回物理参数。名称大小写不敏感。
func SpringPreset(name string) (SpringSpec, bool) {
	s, ok := springPresets[strings.ToLower(strings.TrimSpace(name))]
	return s, ok
}

// Valid 报告参数是否物理有效。
// 除正数约束外必须排除 Inf/NaN：float64 的 +Inf 满足 >0/>=0，若放行会使
// omega0=sqrt(k/m) 变成 Inf，进而在欠阻尼解析解里 cos(Inf*t) 得到 NaN，
// 污染整条动画曲线。NaN 同样不能进入解析解。
func (s SpringSpec) Valid() bool {
	return s.Stiffness > 0 && s.Damping >= 0 && s.Mass > 0 &&
		!math.IsInf(s.Stiffness, 0) && !math.IsInf(s.Damping, 0) && !math.IsInf(s.Mass, 0) &&
		!math.IsNaN(s.Stiffness) && !math.IsNaN(s.Damping) && !math.IsNaN(s.Mass)
}

// sinc 返回 sin(x)/x，在 |x| 极小时用泰勒展开 1 - x²/6 避免 0/0 与精度损失。
func sinc(x float64) float64 {
	if math.Abs(x) < 1e-4 {
		return 1 - x*x/6
	}
	return math.Sin(x) / x
}

func (s SpringSpec) omega0() float64 { return math.Sqrt(s.Stiffness / s.Mass) }
func (s SpringSpec) zeta() float64 {
	return s.Damping / (2 * math.Sqrt(s.Stiffness*s.Mass))
}

// ParseSpring 解析弹簧描述串，返回 (spec, ok)。支持：
//   - 预设名：`smooth` / `snappy` / `bouncy`（可含前后空格）
//   - `spring(smooth)` 等预设包裹形式
//   - `spring(k, c)` / `spring(k, c, m)` 原始物理参数
//
// 非法或数值无效（k<=0 / m<=0 / c<0）返回零值与 ok=false，后端据此回退到
// 既有 easing 行为——与「解析失败静默回退」的既有风格一致。
func ParseSpring(s string) (SpringSpec, bool) {
	raw := strings.TrimSpace(strings.ToLower(s))
	if raw == "" {
		return SpringSpec{}, false
	}
	inner := raw
	if strings.HasPrefix(raw, "spring(") && strings.HasSuffix(raw, ")") {
		inner = strings.TrimSpace(raw[len("spring(") : len(raw)-1])
	}
	if spec, ok := SpringPreset(inner); ok {
		return spec, true
	}
	parts := strings.Split(inner, ",")
	if len(parts) != 2 && len(parts) != 3 {
		return SpringSpec{}, false
	}
	nums := make([]float64, len(parts))
	for i, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return SpringSpec{}, false
		}
		nums[i] = v
	}
	spec := SpringSpec{Stiffness: nums[0], Damping: nums[1], Mass: 1}
	if len(nums) == 3 {
		spec.Mass = nums[2]
	}
	if !springSpecNumericallySafe(spec) {
		return SpringSpec{}, false
	}
	return spec, true
}

// SpringCSSLinear 把弹簧采样成 CSS linear() 缓动函数的控制点串，供 Web 后端使用。
//
// CSS linear() 是浏览器原生、可打断的缓动函数（transition 中途改目标会从当前
// 计算值续接），能把任意采样曲线精确表达。这里对 0→1 的单位弹簧在 [0, duration]
// 上等距取 n 个进度点，输出形如 `linear(0, 0.12 5%, 0.63 20%, ..., 1)`。
// 值可能 >1（过冲）——CSS linear() 允许输出超出 0..1，正是 spring bounce 的观感。
//
// duration 为感知时长（秒），n 为采样点数（缺省/过小按 24 处理，足够拟合 spring）。
func SpringCSSLinear(spec SpringSpec, duration float64, n int) string {
	if !spec.Valid() {
		spec = springPresets["smooth"]
	}
	if duration <= 0 {
		duration = 0.4
	}
	if n < 8 {
		n = 24
	}
	m := NewSpringMotion(spec, 0, 1, 0, 0)
	// 采样物理曲线（含过冲）。物理弹簧在有限时长内未必精确回到 1，末段做短
	// 线性收尾避免硬跳变；首点强制 0、末点强制 1 是 CSS linear() 的锚定要求。
	raw := make([]float64, n+1)
	for i := 1; i < n; i++ {
		p := float64(i) / float64(n)
		raw[i], _, _ = m.Sample(duration * p)
	}
	raw[0], raw[n] = 0, 1
	tailStart := n - max(2, n/10) // 末 10% 线性收敛到 1
	if tailStart < 1 {
		tailStart = 1
	}
	if v := raw[tailStart]; v != 1 {
		for i := tailStart; i < n; i++ {
			f := float64(i-tailStart) / float64(n-tailStart)
			raw[i] = v + (1-v)*f
		}
	}

	var b strings.Builder
	b.WriteString("linear(")
	for i := 0; i <= n; i++ {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strconv.FormatFloat(raw[i], 'f', 4, 64))
		if i > 0 && i < n {
			b.WriteString(" ")
			b.WriteString(strconv.FormatFloat(float64(i)/float64(n)*100, 'f', 2, 64))
			b.WriteString("%")
		}
	}
	b.WriteString(")")
	return b.String()
}

// SpringMotion 是一次弹簧运动的连续状态。它记录起点、目标、初速度与起始时刻；
// Sample 用解析解求任意时刻的位置/速度，因此可被任意时刻打断并从当前状态续接。
type SpringMotion struct {
	spec   SpringSpec
	from   float64 // 起点位置 x0
	target float64 // 目标位置
	v0     float64 // 起点速度
	startS float64 // 起始时刻（秒）
}

// springSpecNumericallySafe 检查由 spec 导出的 ω0 与 ζ 是否为有限值。
// Valid() 只保证各字段本身有限且满足正数约束；但 k·m 可能下溢成 0（ζ=c/0=Inf）、
// ζ² 可能上溢成 Inf（极端阻尼），二者都会让解析解产生 NaN。这里把派生量也纳入校验。
func springSpecNumericallySafe(s SpringSpec) bool {
	if !s.Valid() {
		return false
	}
	km := s.Stiffness * s.Mass
	omega := math.Sqrt(s.Stiffness / s.Mass)
	zeta := s.Damping / (2 * math.Sqrt(km))
	// 过阻尼分支计算 zeta*zeta，极端阻尼下即便 zeta 有限，其平方也会溢出。
	zeta2 := zeta * zeta
	// 评审 P2-#12：k/m 若下溢成 0（k 极小、m 极大），omega=0 本身有限却会让
	// 欠阻尼分支 wd=omega*√(1-ζ²)=0 → b=(v0+a·u0)/wd 除零得 NaN。必须要求
	// omega>0，把这种退化 spec 挡在解析解之外（回退到 smooth 预设）。
	a := zeta * omega
	return omega > 0 && !math.IsInf(omega, 0) && !math.IsNaN(omega) &&
		!math.IsInf(zeta, 0) && !math.IsNaN(zeta) &&
		!math.IsInf(zeta2, 0) && !math.IsNaN(zeta2) &&
		!math.IsInf(a, 0) && !math.IsNaN(a) &&
		!math.IsInf(km, 0) && km > 0
}

// NewSpringMotion 创建一个弹簧运动。nowS 为当前单调时钟秒数；v0 传 0 表示静止起跳，
// 打断续接时传被打断运动在 nowS 的速度（见 ReTarget）。
func NewSpringMotion(spec SpringSpec, from, target, v0, nowS float64) SpringMotion {
	if !springSpecNumericallySafe(spec) {
		spec = springPresets["smooth"]
	}
	// 评审 P2-#12：运动学输入非有限时回退到 0，与 NewFlingMotion 一致。
	// 任一非有限值进入解析解都会污染整条曲线（u0=from-target 变 NaN/Inf）。
	if math.IsNaN(from) || math.IsInf(from, 0) {
		from = 0
	}
	if math.IsNaN(target) || math.IsInf(target, 0) {
		target = 0
	}
	if math.IsNaN(v0) || math.IsInf(v0, 0) {
		v0 = 0
	}
	if math.IsNaN(nowS) || math.IsInf(nowS, 0) {
		nowS = 0
	}
	// 第二轮复核 #4：有限输入之间的派生量也可能溢出（u0=from-target、
	// a*u0、v0+a*u0、omega*u0 等），一旦非有限会让解析解出现 Inf*0=NaN。
	// 第三轮复核 #3：数值保护不得改变用户指定的 target——回退为「从 target
	// 静止起步」（from=target, v0=0），而非把 target 也清零。这样 u0=0、
	// 一切派生量为 0，Sample 恒返回 target，既有限又保持业务目标。
	omega := spec.omega0()
	zeta := spec.zeta()
	a := zeta * omega
	u0 := from - target
	derived := []float64{
		u0,
		a * u0,
		v0 + a*u0,
		omega * u0,
		v0 + omega*u0,
	}
	for _, x := range derived {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			from, v0 = target, 0
			break
		}
	}
	return SpringMotion{spec: spec, from: from, target: target, v0: v0, startS: nowS}
}

// Spec 返回该运动使用的物理参数（供三端序列化/对拍）。
func (m SpringMotion) Spec() SpringSpec { return m.spec }

// ReTarget 在 nowS 时刻把运动重定向到 newTarget：以当前位置为起点、当前速度为初速，
// 保证打断瞬间速度连续（Apple interruptible 的核心）。
func (m SpringMotion) ReTarget(newTarget, nowS float64) SpringMotion {
	pos, vel, _ := m.Sample(nowS)
	return NewSpringMotion(m.spec, pos, newTarget, vel, nowS)
}

// Sample 求 nowS 时刻的 (位置, 速度, 是否已静止)。解析解，纯函数。
//
// 已静止判定：位移与速度都落到相对阈值内（相对起点到目标的振幅，避免大属性量纲
// 与小属性量纲用同一绝对阈值）。静止后位置钳到 target、速度钳到 0，便于后端收尾。
func (m SpringMotion) Sample(nowS float64) (pos, vel float64, settled bool) {
	// 评审 P2-#12：非有限时间输入会让 t=NaN/Inf 经 exp/cos 污染整条曲线，
	// 退化为起始时刻（t=0）取当前运动初态，保证结果有限。
	if math.IsNaN(nowS) || math.IsInf(nowS, 0) {
		nowS = m.startS
	}
	t := nowS - m.startS
	if t < 0 {
		t = 0
	}
	omega := m.spec.omega0()
	zeta := m.spec.zeta()
	// 第二轮复核 #4 / 第三轮复核 #4：omega*t 溢出（极端时间跨度/角频率）会让
	// cos/sin/exp 参数变 Inf 进而产生 NaN。此时须区分两种物理语义：
	//   - 有阻尼且已衰减殆尽（a*t 足够大，exp(-a*t)→0）：收敛到 target；
	//   - 无阻尼（Damping=0，a=0，永不衰减）或衰减不足：相位不可可靠计算，
	//     不能谎称收敛，保留初态并返回未静止，保证结果有限。
	if math.IsInf(omega*t, 0) || math.IsNaN(omega*t) {
		a := zeta * omega
		if a > 0 && !math.IsNaN(a*t) && a*t > 40 {
			return m.target, 0, true
		}
		return m.from, m.v0, false
	}
	u0 := m.from - m.target
	v0 := m.v0

	var u, du float64
	const criticalEps = 1e-6
	switch {
	case zeta < 1-criticalEps: // 欠阻尼
		wd := omega * math.Sqrt(1-zeta*zeta)
		a := zeta * omega
		x := wd * t
		env := math.Exp(-a * t)
		c, s := math.Cos(x), math.Sin(x)
		// 第三轮复核 #2：原公式 b=(v0+a*u0)/wd 在 wd 极小时溢出成 Inf，
		// t=0 时 Inf*sin(0)=NaN 触发兜底，丢失初始速度并误判 settled。
		// 用 B*S 等价替代 (B/wd)*sin(x)，其中 S=t*sinc(x)=sin(x)/wd 数值稳定
		// （sinc(x)=sin(x)/x，x→0 时为 1），彻底消除除以 wd 的奇点：
		//   u  = env*(u0*cos + B*S)
		//   du = env*(v0*cos - a*(B*S) - u0*(wd*sin))
		// t=0 时 S=0、sin=0、cos=1，精确得到 u=u0、du=v0。
		B := v0 + a*u0
		S := t * sinc(x)
		BS := B * S
		u = env * (u0*c + BS)
		du = env * (v0*c - a*BS - u0*(wd*s))
	case zeta > 1+criticalEps: // 过阻尼
		root := math.Sqrt(zeta*zeta - 1)
		// 快根 r1 用 1/(zeta+root) 求：zeta-root 在 zeta 很大时会因
		// sqrt(zeta^2-1) 舍入到 zeta 而灾难性抵消成 0，使慢根错误地
		// 变成 0、位置永远卡在起点。数学上 zeta-root = 1/(zeta+root)。
		sum := zeta + root
		r1 := -omega / sum
		r2 := -omega * sum
		den := r1 - r2
		c1 := (v0 - r2*u0) / den
		c2 := (u0*r1 - v0) / den
		e1, e2 := math.Exp(r1*t), math.Exp(r2*t)
		u = c1*e1 + c2*e2
		du = r1*c1*e1 + r2*c2*e2
	default: // 临界阻尼
		c := v0 + omega*u0
		env := math.Exp(-omega * t)
		u = (u0 + c*t) * env
		du = (c - omega*(u0+c*t)) * env
	}

	// 静止阈值按「本次运动的实际幅度」取相对值，而非把幅度下限钉死为 1：
	// 幅度 = max(|u0|, |v0|/ω)，后者是初速度贡献的位移尺度。极小幅度动画
	// （如 u0=1e-5）此前因 scale=max(1e-5,1)=1 得到 eps=1e-4，t=0 即被误判
	// 静止、直接跳到目标。数值下限用 1e-12 仅防 u0/v0 同为 0 的退化情形，
	// 远小于任何有实际意义的动画幅度，不会吞掉极小幅度运动。
	scale := math.Max(math.Abs(u0), math.Abs(v0)/omega)
	// 第三轮复核 #2：极小 omega 配极大 v0 时 |v0|/omega 会溢出成 Inf，
	// 若放任 eps=Inf，会把任意有限速度误判为「已静止」。尺度不可表示时
	// 退到数值下限，让判定回到「位移与速度都近零」的严格条件。
	if math.IsInf(scale, 0) || math.IsNaN(scale) {
		scale = 0
	}
	if scale < 1e-12 {
		scale = 1e-12
	}
	eps := 1e-4 * scale
	// 第二轮复核 #4：最终位置/速度兜底——派生量（u、du）或 m.target+u 若溢出，
	// 一致回退到收敛态，绝不向调用方返回 NaN/Inf 污染动画曲线。
	pos = m.target + u
	if math.IsNaN(pos) || math.IsInf(pos, 0) || math.IsNaN(du) || math.IsInf(du, 0) {
		return m.target, 0, true
	}
	if math.Abs(u) <= eps && math.Abs(du) <= eps {
		return m.target, 0, true
	}
	return pos, du, false
}

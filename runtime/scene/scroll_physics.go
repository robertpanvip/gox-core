// 滚动手感物理模型：惯性滑行（fling）+ 边界橡皮筋（rubber-band）。
// 与 spring.go 同属 scene 层的"权威数学"：三端（Rust/Web）按此移植并对拍，
// 保证苹果式滚动手感在三端逐值一致。纯函数 / 无渲染依赖。
package scene

import "math"

// FlingMotion 是惯性滑行：速度按指数衰减，位移用解析积分，帧率无关。
//
//	v(t) = v0 · e^(-t/τ)
//	x(t) = from + v0·τ·(1 - e^(-t/τ))
//
// 渐近终点 x(∞) = from + v0·τ。用解析解而非逐帧积分，任意时刻打断都能
// 从当前位置与速度无缝续接（与 SpringMotion 同样的 interruptible 语义）。
type FlingMotion struct {
	from   float64 // 起始位置（px）
	v0     float64 // 起始速度（px/s）
	tau    float64 // 衰减时间常数（s）
	startS float64 // 起始时刻（s）
}

// DefaultFlingTau 是 iOS 风格减速的时间常数（秒）。
// v0·tau 即一次轻扫的总滑行距离；0.33s 在"顺滑"与"不拖沓"之间取平衡。
const DefaultFlingTau = 0.33

// flingStopVel 是静止判定速度阈值（px/s）：低于此值视觉上已停止。
const flingStopVel = 8.0

// NewFlingMotion 创建一次惯性滑行。tau<=0 或非有限时回退到 DefaultFlingTau；
// from/v0/startS 非有限时回退到 0，避免 NaN/Inf 经 exp 传播污染整条曲线。
func NewFlingMotion(from, v0, tau, startS float64) FlingMotion {
	if tau <= 0 || math.IsNaN(tau) || math.IsInf(tau, 0) {
		tau = DefaultFlingTau
	}
	if math.IsNaN(from) || math.IsInf(from, 0) {
		from = 0
	}
	if math.IsNaN(v0) || math.IsInf(v0, 0) {
		v0 = 0
	}
	if math.IsNaN(startS) || math.IsInf(startS, 0) {
		startS = 0
	}
	// 评审 P2-#12 / 第二轮复核 #3：v0、tau 各自有限但乘积可能溢出成 Inf
	// （如 1e300*1e300），且即便 v0*tau 有限，加上 from 后最终位置
	// from + v0·tau·(1-e^-t/τ) 仍可能溢出（如 from=1e308, v0=1e308, tau=2）。
	// 约束总位移 |v0*tau| 不超过「MaxFloat64 - |from|」（保守取最坏同向情况，
	// 留 1e-12 相对余量吸收浮点舍入），保证任意时刻位置有限且保留方向。
	if v0 != 0 {
		maxDisp := math.MaxFloat64 - math.Abs(from)
		if maxDisp < 0 {
			maxDisp = 0
		}
		maxDisp *= 1 - 1e-12
		disp := v0 * tau
		if math.IsInf(disp, 0) || math.Abs(disp) > maxDisp {
			// maxDisp/tau 仅在 tau 极小时溢出，但那种情况下 v0*tau 不可能超出
			// maxDisp（除非 v0 自身已近 MaxFloat64 且 tau 并非极小），故此处安全。
			safeV0 := maxDisp / tau
			if !math.IsInf(safeV0, 0) {
				v0 = math.Copysign(safeV0, v0)
			}
		}
	}
	return FlingMotion{from: from, v0: v0, tau: tau, startS: startS}
}

// Sample 返回 (位置, 速度, 是否已静止)。速度低于阈值时报告静止，但位置仍取
// 当前解析值而非直接跳到渐近终点——后者会在停止瞬间造成 v_stop*tau 的可见跳变。
// 连续逼近保证位置单调、帧间连续，残差（渐近终点 - 当前位置 = v*tau）随衰减
// 趋近 0，视觉上等同停住。
func (m FlingMotion) Sample(nowS float64) (float64, float64, bool) {
	// 评审 P2-#12：非有限时间输入会让 t=NaN/Inf 经 exp 污染结果，退化为起始
	// 时刻（t=0）取运动初态，保证有限。
	if math.IsNaN(nowS) || math.IsInf(nowS, 0) {
		nowS = m.startS
	}
	t := nowS - m.startS
	if t < 0 {
		t = 0
	}
	decay := math.Exp(-t / m.tau)
	v := m.v0 * decay
	// 用 -expm1(-t/tau) 代替 1-exp(-t/tau)：t 极小时后者因两接近数相减丢失
	// 精度（甚至得 0），expm1 在小参数下保持相对精度，位移更平滑。
	pos := m.from + m.v0*m.tau*(-math.Expm1(-t/m.tau))
	if math.Abs(v) < flingStopVel {
		return pos, 0, true
	}
	return pos, v, false
}

// RubberConstant 是橡皮筋饱和系数（相对视口尺寸）。0.55 对应 iOS 常见的
// 边界阻尼观感：越界位移在视口 55% 处渐近饱和，不会被拖到无穷远。
const RubberConstant = 0.55

// RubberBand 把越界位移 x（px，正值）压缩为显示位移。
//
//	f(x) = (c·x) / (c + x),  c = RubberConstant · extent
//
// 小 x 时近似线性（跟手），大 x 时渐近饱和到 c。x<=0 返回 0；extent<=0
// 时按 1 处理，避免除零。纯函数，三端可逐值对拍。
func RubberBand(x, extent float64) float64 {
	if x <= 0 || math.IsNaN(x) {
		return 0
	}
	// extent 非有限（Inf/NaN）时回退到 1，避免 c=Inf 导致 c/x=Inf、Inf/Inf=NaN。
	if extent <= 0 || math.IsNaN(extent) || math.IsInf(extent, 0) {
		extent = 1
	}
	c := RubberConstant * extent
	// 等价变形 f(x)=c/(1+c/x)：x 极大时 c*x 会溢出成 +Inf，
	// 而 1+c/x 中 c/x→0，结果稳定收敛到 c。
	return c / (1 + c/x)
}

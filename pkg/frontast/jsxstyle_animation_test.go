package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// JSX style transition/animation 档字节对拍（对齐 compiler.styleobj.go 的
// transitionObjLower / animationObjTokens / animationStringTokens /
// buildAnimationStyleTokens / keyframeArrayTokens / keyframeObjTokens）。
//   - transition 对象形式 → CSS 简写字符串（属性的 camel→kebab、数字时长 ms、
//     字符串时长原样透传、easing 五档缺省 ease、多属性 ", " 拼接）；
//   - animation 对象形式（含 keyframes）与字符串简写形式都 lower 成
//     &scene.AnimationStyle{...}（字段顺序 Name→Duration→Iterations→Keyframes，
//     iterations -1/infinite→"infinite"，props 递归 scene.Style{...}）。
var jsxStyleAnimationCases = []struct{ name, src string }{
	// transition 对象形式
	{"trans-obj-single", `package main
func main() { _ = <div style={{ transition: { opacity: { duration: 300 } } }}>x</div> }
`},
	{"trans-obj-multi", `package main
func main() { _ = <div style={{ transition: { opacity: { duration: 300, easing: "ease" }, transform: { duration: "200ms", easing: "linear" } } }}>x</div> }
`},
	{"trans-obj-kebab", `package main
func main() { _ = <div style={{ transition: { fontSize: { duration: 250, easing: "ease-out" }, borderRadius: { duration: "0.3s" } } }}>x</div> }
`},
	{"trans-obj-frac", `package main
func main() { _ = <div style={{ transition: { width: { duration: ".4s", easing: "ease-in-out" } } }}>x</div> }
`},
	{"trans-str", `package main
func main() { _ = <div style={{ transition: "opacity 300ms ease, transform 200ms linear" }}>x</div> }
`},
	{"trans-easings", `package main
func main() { _ = <div style={{ transition: { a: { duration: 1, easing: "linear" }, b: { duration: 2, easing: "ease-in" }, c: { duration: 3, easing: "ease-out" }, d: { duration: 4, easing: "ease-in-out" } } }}>x</div> }
`},
	{"trans-mixed", `package main
func main() { _ = <div style={{ color: "red", fontSize: 12, transition: { opacity: { duration: 300 } }, hover: { bg: "#eee" } }}>x</div> }
`},
	{"trans-kebab-direct", `package main
func main() { _ = <div style={{ transition: { "background-color": { duration: 150, easing: "ease" } } }}>x</div> }
`},
	// animation 字符串简写形式
	{"anim-str", `package main
func main() { _ = <div style={{ animation: "blink 1.06s infinite" }}>x</div> }
`},
	{"anim-str-finite", `package main
func main() { _ = <div style={{ animation: "fade 2s 3" }}>x</div> }
`},
	{"anim-str-nodefault-iter", `package main
func main() { _ = <div style={{ animation: "pulse 1.5s" }}>x</div> }
`},
	// animation 对象形式
	{"anim-obj", `package main
func main() { _ = <div style={{ animation: { name: "blink", duration: 1000, iterations: -1 } }}>x</div> }
`},
	{"anim-obj-kf", `package main
func main() { _ = <div style={{ animation: { duration: 1000, iterations: -1, keyframes: [ { offset: 0, props: { opacity: 0, transform: "translateX(-100%)" } }, { offset: 1, props: { opacity: 1 } } ] } }}>x</div> }
`},
	{"anim-iter-str", `package main
func main() { _ = <div style={{ animation: { name: "spin", duration: "2s", iterations: "infinite" } }}>x</div> }
`},
	{"anim-iter-int", `package main
func main() { _ = <div style={{ animation: { name: "spin", duration: 500, iterations: 2 } }}>x</div> }
`},
	{"anim-kf-no-name", `package main
func main() { _ = <div style={{ animation: { duration: 800, keyframes: [ { offset: 0, props: { opacity: 0 } }, { offset: "1", props: { opacity: 1 } } ] } }}>x</div> }
`},
	{"anim-mixed", `package main
func main() { _ = <div style={{ color: "red", animation: "fade 1s infinite", transition: { opacity: { duration: 200 } } }}>x</div> }
`},
}

func TestJSXStyleAnimationRoundTrip(t *testing.T) {
	for _, c := range jsxStyleAnimationCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

func TestJSXStyleAnimationLowerParity(t *testing.T) {
	for _, c := range jsxStyleAnimationCases {
		t.Run(c.name, func(t *testing.T) {
			res, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			got := Print(Lower(Parse(c.src)))
			if got != res.GoSource {
				t.Errorf("字节对拍不一致\n got=%q\nwant=%q", got, res.GoSource)
			}
		})
	}
}

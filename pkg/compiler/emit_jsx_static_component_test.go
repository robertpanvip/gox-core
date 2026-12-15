package compiler

import (
	"strings"
	"testing"
)

func TestCompileStaticJSXComponentWithoutProps(t *testing.T) {
	src := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
func Counter() *scene.Instance {
  sig count = 0
  return <button onClick={() => count = count + 1}>点击 {count} 次</button>
}
func App() *scene.Instance { return <Counter/> }
`
	res, err := Compile("static.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.GoSource, "Counter(scene.Props") {
		t.Fatalf("无参数组件被错误降级为 scene.Props:\n%s", res.GoSource)
	}
	if !strings.Contains(nows(res.GoSource), "p_Counter()") {
		t.Fatalf("缺少无参数组件调用 p_Counter():\n%s", res.GoSource)
	}
}

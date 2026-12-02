package compiler

import (
	"strings"
	"testing"
)

// if/else-if/else 属性指令：写在兄弟元素上，由编译器聚合成 BranchGetter，
// 且指令属性绝不能作为普通 Props 传给组件。

func TestIfDirectiveFragment(t *testing.T) {
	got := compileOK(t, "ifdir.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
func Loading(props gxscene.Props) *gxscene.Instance { return nil }
func Error(props gxscene.Props) *gxscene.Instance { return nil }
func Content(props gxscene.Props) *gxscene.Instance { return nil }
func main() {
	sig loading = true
	sig failed = false
	_ = <>
		<Loading if={loading} />
		<Error else-if={failed} />
		<Content else />
	</>
}
`)
	containsAll(t, got,
		"gxscene.OpBranch", "gxscene.BranchGetter",
		"if loading()", "return 0",
		"if failed()", "return 1",
		"return 2", // else 兜底索引
		`Arg:"Loading"`, `Arg:"Error"`, `Arg:"Content"`,
		"Loading(gxscene.Props{})", "Error(gxscene.Props{})", "Content(gxscene.Props{})",
	)
	// 关键约束：if/else-if/else 不得作为普通 Props 传给组件。
	for _, forbidden := range []string{`"if":`, `"else-if":`, `"else":`} {
		if strings.Contains(got, forbidden) {
			t.Errorf("if 指令不应作为普通 Props 传递，产物含 %q:\n---\n%s\n---", forbidden, got)
		}
	}
}

// 单个 if（无 else）：selector 无匹配返回 -1，Branch 渲染空。
func TestIfDirectiveSingle(t *testing.T) {
	got := compileOK(t, "ifdir1.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
func Badge(props gxscene.Props) *gxscene.Instance { return nil }
func main() {
	sig ok = true
	_ = <div><Badge if={ok} /></div>
}
`)
	containsAll(t, got,
		"gxscene.OpBranch", "gxscene.BranchGetter",
		"if ok()", "return 0", "return -1",
		"Badge(gxscene.Props{})",
	)
}

// 原生元素同样支持属性指令。
func TestIfDirectiveNativeElement(t *testing.T) {
	got := compileOK(t, "ifdirnative.gx", `package main
func main() {
	sig show = true
	_ = <div>
		<span if={show}>yes</span>
		<b else>no</b>
	</div>
}
`)
	containsAll(t, got,
		"gxscene.OpBranch", "gxscene.BranchGetter",
		"if show()", "return 0", "return 1",
		`Arg:"yes"`, `Arg:"no"`,
	)
	// 原生元素的指令属性也不得落成 OpAttr。
	for _, forbidden := range []string{`Key:"if"`, `Key:"else"`} {
		if strings.Contains(got, forbidden) {
			t.Errorf("if 指令不应落成普通属性 %q:\n---\n%s\n---", forbidden, got)
		}
	}
}

// <div> 包裹（单一 JSX token）走 parseElement 层的聚合，与 Fragment 路径一致。
func TestIfDirectiveInDiv(t *testing.T) {
	got := compileOK(t, "ifdirdiv.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
func A(props gxscene.Props) *gxscene.Instance { return nil }
func B(props gxscene.Props) *gxscene.Instance { return nil }
func main() {
	sig n = 1
	_ = <div><A if={n == 1} /><B else /></div>
}
`)
	containsAll(t, got,
		"gxscene.OpBranch", "gxscene.BranchGetter",
		"if n() == 1", "return 0", "return 1",
	)
}

// 普通属性与指令共存：指令剔除、普通属性保留。
func TestIfDirectiveKeepsOtherProps(t *testing.T) {
	got := compileOK(t, "ifdirprops.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
func Card(props gxscene.Props) *gxscene.Instance { return nil }
func main() {
	sig ok = true
	_ = <div><Card if={ok} title="hi" /></div>
}
`)
	containsAll(t, got,
		"gxscene.OpBranch", "gxscene.BranchGetter",
		`"title":`, // 普通属性保留
	)
	if strings.Contains(got, `"if":`) {
		t.Errorf("if 指令不应作为普通 Props 传递:\n---\n%s\n---", got)
	}
}

// 块语法内嵌套属性指令：条件块的子节点也参与 fold。
func TestIfDirectiveNestedInBlock(t *testing.T) {
	got := compileOK(t, "ifdirnest.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
func X(props gxscene.Props) *gxscene.Instance { return nil }
func Y(props gxscene.Props) *gxscene.Instance { return nil }
func main() {
	sig outer = true
	sig inner = true
	_ = <div>
		if outer {
			<X if={inner} />
			<Y else />
		}
	</div>
}
`)
	containsAll(t, got,
		"gxscene.BranchGetter",
		"if outer()", "if inner()", "return 0", "return 1",
	)
}

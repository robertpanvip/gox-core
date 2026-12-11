package compiler_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// TestForTypedEmitBuilds 验证零装箱快路径生成的代码能通过真实 go build。
// ForGetterOfSignalTyped[T,K] 的 comparable 约束是编译期检查，go/parser 与分析层
// 都抓不到误切——只有真实编译才能证明「保守判断不会生成非法 Go」。
func TestForTypedEmitBuilds(t *testing.T) {
	res, err := compiler.CompileScene("for_typed_emit.gx", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type User struct { id int; name string }
func main() {
	sig users = []User{{1,"Tom"}}
	_ = <ul><For each={users} key={(u) => u.id}>{(u User) => <li>{u.name}</li>}</For></ul>
}
`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.GoSource, "scene.ForGetterOfSignalTyped[p_User,int]") {
		t.Fatalf("应发射零装箱快路径，got:\n%s", res.GoSource)
	}

	_, file, _, _ := runtime.Caller(0)
	root := filepath.Dir(filepath.Dir(filepath.Dir(file))) // pkg/compiler/x_test.go → gox-core
	dirName := "for_typed_emit_" + strconv.Itoa(os.Getpid())
	dir := filepath.Join(root, "internal", dirName)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(res.GoSource), 0644); err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(os.TempDir(), "for_typed_emit_"+strconv.Itoa(os.Getpid()))
	defer os.Remove(bin)
	cmd := exec.Command("go", "build", "-o", bin, "./"+dirName)
	cmd.Dir = filepath.Join(root, "internal")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("零装箱快路径产物 go build 失败: %v\n--- build output ---\n%s\n--- source ---\n%s", err, out, res.GoSource)
	}
}

// TestForTypedEmitFallbackNonComparable 元素含 slice 字段（不可比较）时必须回退旧
// ForGetterOfSignal[T]，不得切到 comparable 快路径，否则生成代码 go build 失败。
func TestForTypedEmitFallbackNonComparable(t *testing.T) {
	res, err := compiler.CompileScene("for_typed_fallback.gx", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type Cell struct { id int; kids []Cell }
func main() {
	sig cells = []Cell{{1,nil}}
	_ = <ul><For each={cells} key={(c) => c.id}>{(c Cell) => <li>{c.id}</li>}</For></ul>
}
`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.GoSource, "scene.ForGetterOfSignal[p_Cell]") {
		t.Fatalf("不可比较元素应回退旧路径，got:\n%s", res.GoSource)
	}
	if strings.Contains(res.GoSource, "ForGetterOfSignalTyped") {
		t.Fatalf("不可比较元素不应切到 Typed，got:\n%s", res.GoSource)
	}
}

// TestForTypedEmitFallbackNoKey 省略 key 时无法构造具体 K，必须回退旧路径（key=nil）。
func TestForTypedEmitFallbackNoKey(t *testing.T) {
	res, err := compiler.CompileScene("for_typed_nokey.gx", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type User struct { id int; name string }
func main() {
	sig users = []User{{1,"Tom"}}
	_ = <ul><For each={users}>{(u User) => <li>{u.name}</li>}</For></ul>
}
`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.GoSource, "scene.ForGetterOfSignal[p_User]") {
		t.Fatalf("省略 key 应回退旧路径，got:\n%s", res.GoSource)
	}
	if strings.Contains(res.GoSource, "ForGetterOfSignalTyped") {
		t.Fatalf("省略 key 不应切到 Typed，got:\n%s", res.GoSource)
	}
}

package typecheck

// typeformat_test.go —— code review P2：统一类型展示 FormatType 必须
//   - 无同名包歧义时输出与历史（p.Name()）完全一致；
//   - 同名不同 import path 的包自动消歧，消除 `util.T` 无法区分的歧义。

import (
	"go/types"
	"strings"
	"testing"
)

func TestFormatTypeNoAmbiguityUnchanged(t *testing.T) {
	// 单个外部包 foo：历史输出 foo.T，消歧不应改变。
	foo := types.NewPackage("example.com/foo", "foo")
	T := types.NewNamed(types.NewTypeName(0, foo, "T", nil), types.Typ[types.Int], nil)
	base := func(p *types.Package) string {
		if p == nil {
			return ""
		}
		return p.Name()
	}
	got := FormatType(T, base)
	if got != "foo.T" {
		t.Fatalf("无歧义输出应保持不变，得到 %q", got)
	}
}

func TestFormatTypeDisambiguatesSameName(t *testing.T) {
	// 两个不同 import path 的包都叫 util。
	a := types.NewPackage("example.com/a/util", "util")
	b := types.NewPackage("example.com/b/util", "util")
	TA := types.NewNamed(types.NewTypeName(0, a, "A", nil), types.Typ[types.Int], nil)
	TB := types.NewNamed(types.NewTypeName(0, b, "B", nil), types.Typ[types.Int], nil)

	// 构造一个签名 func(TA, TB)：同一类型文本里出现两个同名包。
	sig := types.NewSignatureType(nil, nil, nil,
		types.NewTuple(types.NewParam(0, a, "x", TA), types.NewParam(0, b, "y", TB)),
		nil, false)

	base := func(p *types.Package) string {
		if p == nil {
			return ""
		}
		return p.Name()
	}
	got := FormatType(sig, base)
	// 两个 util 应分别消歧为 a/util、b/util（父目录/包名）。
	for _, want := range []string{"a/util.A", "b/util.B"} {
		if !strings.Contains(got, want) {
			t.Fatalf("应消歧出 %q，得到 %q", want, got)
		}
	}
	// 不应出现未被限定的裸 " util."（行首除外）：两个类型都应带 a/ b/ 前缀。
	if strings.Contains(got, "func(util.") || strings.Contains(got, ", util.") {
		t.Fatalf("不应残留歧义的裸 util. 限定，得到 %q", got)
	}
}

func TestDisambiguatePathVersionSuffix(t *testing.T) {
	if got := disambiguatePath("example.com/lib/v2"); got != "example.com/lib" {
		t.Fatalf("版本后缀路径消歧 = %q, want example.com/lib", got)
	}
	if got := disambiguatePath("example.com/a/util"); got != "a/util" {
		t.Fatalf("普通路径消歧 = %q, want a/util", got)
	}
	if got := disambiguatePath("util"); got != "util" {
		t.Fatalf("无斜杠路径 = %q, want util", got)
	}
}

func TestShortestUniqueSuffix(t *testing.T) {
	cases := []struct {
		name    string
		target  string
		paths   []string
		want    string
	}{
		{
			"末段即唯一", "a/util", []string{"a/util", "b/util"}, "a/util",
		},
		{
			"末两段相同需全路径", "github.com/foo/util",
			[]string{"github.com/foo/util", "gitlab.com/foo/util"}, "github.com/foo/util",
		},
		{
			"三段才唯一", "github.com/foo/util",
			[]string{"github.com/foo/util", "gitlab.com/foo/util", "bitbucket.org/foo/util"}, "github.com/foo/util",
		},
	}
	for _, c := range cases {
		set := map[string]bool{}
		for _, p := range c.paths {
			set[p] = true
		}
		got := shortestUniqueSuffix(c.target, set)
		if got != c.want {
			t.Errorf("[%s] shortestUniqueSuffix(%q) = %q, want %q", c.name, c.target, got, c.want)
		}
	}
	// 唯一性契约：所有冲突 path 的展示名两两不同。
	set := map[string]bool{"github.com/foo/util": true, "gitlab.com/foo/util": true}
	seen := map[string]bool{}
	for p := range set {
		s := shortestUniqueSuffix(p, set)
		if seen[s] {
			t.Fatalf("消歧后展示名冲突：%q", s)
		}
		seen[s] = true
	}
}

// 别名参与冲突统计：collectPkgNames 遇到 *types.Alias 应记录其目标包。
func TestCollectPkgNamesAlias(t *testing.T) {
	foo := types.NewPackage("a/foo", "foo")
	aliasObj := types.NewTypeName(0, foo, "Alias", nil)
	target := types.NewNamed(types.NewTypeName(0, foo, "T", nil), types.Typ[types.Int], nil)
	alias := types.NewAlias(aliasObj, target)
	acc := map[string]map[string]bool{}
	collectPkgNames(alias, acc, map[types.Type]bool{})
	if !acc["foo"]["a/foo"] {
		t.Fatalf("别名目标包未计入冲突统计：%v", acc)
	}
}

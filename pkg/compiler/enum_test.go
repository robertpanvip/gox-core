package compiler

import "testing"

// enum 成员点号引用：GX 的 color.red 必须改写为裸常量 ColorRed。
// Go 没有「类型的成员常量」语法，selector 机械 upperFirst 产出的 Color.Red
// 是无效 Go（go/types: Color.Red undefined）。

func TestEnumDottedMemberRef(t *testing.T) {
	src := `package main

pub enum color { red, green, blue }

func main() {
    c := color.red
    _ = c
}
`
	got := compileOK(t, "enumdot.gx", src)
	containsAll(t, got, "c := ColorRed")
}

func TestEnumDottedMemberRefPrivate(t *testing.T) {
	// 私有 enum：常量前缀保持小写原名（codeOk），点号引用同样改写。
	src := `package main

enum code { ok, fail }

func f() code {
    return code.ok
}
`
	got := compileOK(t, "enumdot2.gx", src)
	containsAll(t, got, "return codeOk")
}

func TestEnumDottedNonMemberStaysSelector(t *testing.T) {
	// 非成员（如 String 方法、未知名）不走改写，保留 selector 形态。
	src := `package main

pub enum color { red, green }

func main() {
    s := color.string
    _ = s
}
`
	got := compileOK(t, "enumdot3.gx", src)
	containsAll(t, got, "s := Color.String")
}

func TestEnumDottedMemberRefInArgs(t *testing.T) {
	// 成员引用出现在调用参数/多成员混用中同样改写。
	src := `package main

pub enum color { red, green, blue }

func take(a color, b color) color {
    if a.is(b) {
        return a
    }
    return b
}

func main() {
    _ = take(color.red, color.blue)
}
`
	got := compileOK(t, "enumdot4.gx", src)
	containsAll(t, got, "take(ColorRed, ColorBlue)")
}

package compiler

import "testing"

// TestWriteOpText 是写运算符识别的独立权威测试：期望值全部硬编码，不依赖
// isWriteOpText 自身或任何派生函数，因此能抓到"权威定义本身漏了某运算符"
// （例如未来误删 &^=），这是自证式派生测试做不到的。
func TestWriteOpText(t *testing.T) {
	cases := []struct {
		op   string
		want bool
	}{
		// 写运算符：简单赋值 + 11 个复合赋值 + 自增自减。
		{"=", true},
		{"+=", true}, {"-=", true}, {"*=", true}, {"/=", true}, {"%=", true},
		{"&=", true}, {"|=", true}, {"^=", true}, {"<<=", true}, {">>=", true}, {"&^=", true},
		{"++", true}, {"--", true},
		// 前尾空格应被 TrimSpace 归一化。
		{" += ", true}, {"&^= ", true},
		// 非写运算符：比较 / 算术 / 逻辑 / 短声明 / 通道 / 其他。
		{"==", false}, {"!=", false}, {"<", false}, {">", false}, {"<=", false}, {">=", false},
		{"+", false}, {"-", false}, {"*", false}, {"/", false}, {"%", false},
		{"&", false}, {"|", false}, {"^", false}, {"<<", false}, {">>", false}, {"&^", false},
		{"&&", false}, {"||", false}, {"!", false}, {"<-", false},
		{":=", false}, {".", false}, {"?", false}, {":", false}, {"", false},
	}
	for _, tc := range cases {
		if got := isWriteOpText(tc.op); got != tc.want {
			t.Errorf("isWriteOpText(%q) = %v, want %v", tc.op, got, tc.want)
		}
	}
}

// TestCompoundOpCompleteness 锁定"全部 11 个复合赋值运算符"的硬编码清单，
// 与 TestWriteOpText 一起构成两层保障：权威定义正确 + 派生剔除规则正确。
// 若未来 Go 新增复合赋值运算符，本测试与 TestWriteOpText 须同步更新。
func TestCompoundOpCompleteness(t *testing.T) {
	all := []string{"+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>=", "&^="}
	for _, op := range all {
		if !isWriteOpText(op) {
			t.Errorf("isWriteOpText(%q) = false, 复合赋值运算符应判为写操作", op)
		}
		if !isFlatCompoundOp(op) {
			t.Errorf("isFlatCompoundOp(%q) = false, 复合赋值运算符应判为可展开写", op)
		}
	}
	// 非写运算符与简单赋值/自增自减都不是"复合赋值"（isFlatCompoundOp 剔除）。
	// 自增自减本身是写操作（isWriteOpText=true），其余非写运算符两者皆 false。
	for _, op := range []string{"=", "++", "--"} {
		if !isWriteOpText(op) {
			t.Errorf("isWriteOpText(%q) = false, 应判为写操作", op)
		}
		if isFlatCompoundOp(op) {
			t.Errorf("isFlatCompoundOp(%q) = true, 简单赋值/自增自减不应算复合赋值", op)
		}
	}
	for _, op := range []string{"==", "!=", "<", ">", ":=", "", " + "} {
		if isFlatCompoundOp(op) {
			t.Errorf("isFlatCompoundOp(%q) = true, 非写运算符应判为 false", op)
		}
	}
}

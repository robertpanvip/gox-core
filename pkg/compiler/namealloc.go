package compiler

import "strconv"

// NameManager 是通用的编译期名称管理器（冲突消解器）。
//
// 编译期多个 transform 需要生成新的 Go 标识符：import 包别名、表达式降级产生的
// 临时变量、applyDefaults 辅助函数名、JSX 模板槽位变量等。若生成名与源码里已有
// 标识符（局部变量、参数、函数、类型、字段、import 别名）重名，轻则遮蔽语义、
// 重则 go build 报 "redeclared in this block"。过去各 transform 各自为政，有的
// 直接硬编码名字、有的手写 base2/base3 后缀，规则与起点都不统一。
//
// NameManager 把「已占用名」集合与「无冲突分配」收敛到一处：
//   - Reserve 登记一个已占用名（源码标识符，或先前已分配的名字）；
//   - Alloc 为 base 分配一个未占用的名字，优先 base，冲突则 base2、base3…
//     （后缀从 2 起，保持 runtime 依赖 list2 等历史产物的兼容），分配后立即占用。
//
// 它不依赖 token 流、不认识 GX 语义，因此任何 transform 都能复用：
// 既可用于包别名（ImportManager），也可用于变量名、函数名等任意生成名。
// 调用方若需保留 GX 特有例外（如 Signal.xxx 不占用），收集阶段自行决定是否 Reserve。
type NameManager struct {
	used map[string]bool
}

// NewNameManager 创建一个空的名称管理器。
func NewNameManager() *NameManager {
	return &NameManager{used: make(map[string]bool)}
}

// Reserve 登记一个已占用名。空串与 Go 关键字直接忽略（关键字不参与冲突）。
func (m *NameManager) Reserve(name string) {
	if name == "" || isGoKeyword(name) {
		return
	}
	m.used[name] = true
}

// ReserveAll 批量登记已占用名。
func (m *NameManager) ReserveAll(names ...string) {
	for _, n := range names {
		m.Reserve(n)
	}
}

// IsUsed 报告 name 是否已被占用。
func (m *NameManager) IsUsed(name string) bool { return m.used[name] }

// Alloc 为 base 分配一个无冲突名：base 空闲时返回 base，否则依次尝试
// base2、base3…，返回第一个空闲名并登记为占用。后续 Alloc 不会重复分配。
func (m *NameManager) Alloc(base string) string {
	name := m.peek(base)
	m.Reserve(name)
	return name
}

// AllocN 与 Alloc 相同，但可指定后缀起点（start）；start<2 时按 2 处理。
// 供需要自定义后缀序列的 transform 使用（默认场景请用 Alloc）。
func (m *NameManager) AllocN(base string, start int) string {
	if start < 2 {
		start = 2
	}
	name := base
	if m.used[name] {
		for n := start; ; n++ {
			cand := base + strconv.Itoa(n)
			if !m.used[cand] {
				name = cand
				break
			}
		}
	}
	m.Reserve(name)
	return name
}

// peek 返回 base 对应的第一个空闲名，但不占用（Alloc 内部使用）。
func (m *NameManager) peek(base string) string {
	name := base
	for n := 2; m.used[name]; n++ {
		name = base + strconv.Itoa(n)
	}
	return name
}

// ReserveIdents 是面向 token 流的便捷收集器：把 toks 里所有「非生成」标识符
// 登记为已占用名。skip 回调返回 true 的 token 会被跳过——收集阶段可用它实现
// GX 特有例外（如 Signal.xxx 不占用包名）。
func (m *NameManager) ReserveIdents(toks []Token, skip func(i int, t Token) bool) {
	for i, t := range toks {
		if t.Kind != Ident || t.IsGen || isGoKeyword(t.Text) {
			continue
		}
		if skip != nil && skip(i, t) {
			continue
		}
		m.Reserve(t.Text)
	}
}

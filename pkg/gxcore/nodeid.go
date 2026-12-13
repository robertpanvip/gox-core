package gxcore

import (
	"unicode/utf8"
)

// NodeID 是节点的稳定身份。0 保留为 null（对齐 framework 的 NULL_ID）。
// 语义来源已切到 compiler：NodeID 直接取标识符叶的字节偏移 +1（0 留给 Null），
// 稳定且唯一，仅在单次查询内往返，调用方不跨查询持久化。
type NodeID uint64

// NullNodeID 表示「无节点」。
const NullNodeID NodeID = 0

// nodeIDAt 把字节偏移（0 基）转成 NodeID（+1 避开 Null）。
func nodeIDAt(off int) NodeID {
	if off < 0 {
		return NullNodeID
	}
	return NodeID(off + 1)
}

// offsetOfNodeID 是 nodeIDAt 的逆：取回字节偏移。
func offsetOfNodeID(id NodeID) int {
	if id == NullNodeID {
		return -1
	}
	return int(id) - 1
}

// utf16At 把源码的 UTF-8 字节偏移映射到 UTF-16 code unit 偏移。
// 与 framework simplelang 的约定一致：Snapshot 区间用 UTF-16，byte 偏移仅作完整投影。
// 计算 src[:byteOff] 对应的 UTF-16 code unit 数。
func utf16At(src string, byteOff int) int {
	if byteOff <= 0 {
		return 0
	}
	if byteOff > len(src) {
		byteOff = len(src)
	}
	units := 0
	for i := 0; i < byteOff; {
		r, size := utf8.DecodeRuneInString(src[i:])
		if r > 0xFFFF {
			units += 2
		} else {
			units++
		}
		i += size
	}
	return units
}

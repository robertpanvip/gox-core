package gxcore

import (
	"strconv"
	"unicode/utf8"
)

// nodeId 算法与 remote-psi/runtime-go/tree/nodeid.go 的 stableIDChild 完全一致：
//
//	path = FormatUint(parentID) + "/" + FormatUint(typeID) + ":" + name + "#" + Itoa(ordinal)
//	id   = FNV-1a 64(path)
//
// 这样 gxcore 产出的 NodeID 与 framework Snapshot 的稳定 id 语义同构，P2 投影
// 时可以直接透传，无需重新分配 id。
const (
	fnvOffset64 = uint64(14695981039346656037)
	fnvPrime64  = uint64(1099511628211)
)

func fnv1a(b []byte) uint64 {
	h := fnvOffset64
	for i := 0; i < len(b); i++ {
		h ^= uint64(b[i])
		h *= fnvPrime64
	}
	return h
}

// childNodeID 生成子节点稳定 ID。ordinal 是同名同类型兄弟中的序号（从 0）。
func childNodeID(parentID NodeID, kind NodeKind, name string, ordinal int) NodeID {
	var scratch [128]byte
	b := scratch[:0]
	b = strconv.AppendUint(b, uint64(parentID), 10)
	b = append(b, '/')
	b = strconv.AppendUint(b, uint64(kind), 10)
	b = append(b, ':')
	b = append(b, name...)
	b = append(b, '#')
	b = strconv.AppendInt(b, int64(ordinal), 10)
	return NodeID(fnv1a(b))
}

// utf16Offsets 把源码的 UTF-8 字节偏移映射到 UTF-16 code unit 偏移。
// 与 framework simplelang 的约定一致：Snapshot 区间用 UTF-16，byte 偏移仅作完整投影。
func utf16Offset(src string) int {
	units := 0
	for i := 0; i < len(src); {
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

// utf16At 计算 src[:byteOff] 对应的 UTF-16 code unit 数。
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

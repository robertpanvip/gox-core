package compiler

import (
	"reflect"
	"testing"
)

// mkToks 快速构造一个标识符 token 流，文本即下标，便于逐 token 比对。
func mkToks(n int) []Token {
	out := make([]Token, n)
	for i := range out {
		out[i] = Token{Kind: Ident, Text: string(rune('A' + i))}
	}
	return out
}

// TestReplaceRangeInPlaceParity 验证原地替换与慢速参考实现 replaceRange 语义完全一致。
// 覆盖净增长、净变短、等长、尾部为空、插入到中部等多种情形，以及多次降序叠加。
func TestReplaceRangeInPlaceParity(t *testing.T) {
	// cases: n, from, to, 替换长度
	cases := []struct {
		name        string
		n, from, to int
		replLen     int
	}{
		{"净增长-中部", 10, 3, 5, 6},
		{"净变短-中部", 10, 2, 7, 2},
		{"等长-中部", 10, 4, 6, 2},
		{"尾部为空-替换到末尾", 10, 6, 10, 4},
		{"插入到头部-零长区间", 10, 0, 0, 3},
		{"插入到末尾-零长区间", 10, 10, 10, 3},
		{"整个流替换", 8, 0, 8, 5},
		{"单token净增长", 5, 2, 3, 7},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := mkToks(c.n)
			repl := mkToks(c.replLen)
			// 参考实现：replaceRange 返回新切片
			want := replaceRange(append([]Token{}, src...), c.from, c.to, repl)
			// 原地实现：预留充足 buf
			buf := make([]Token, c.n+c.replLen+8)
			copy(buf, src)
			gotN := replaceRangeInPlace(buf, c.n, c.from, c.to, repl)
			got := buf[:gotN]
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("不一致\n got(%d)=%v\nwant(%d)=%v", gotN, toTexts(got), len(want), toTexts(want))
			}
		})
	}
}

// TestReplaceRangeInPlaceDescending 模拟 downgradeSignalFields 的多次降序替换，
// 与逐步 replaceRange 的参考结果逐 token 比对。
func TestReplaceRangeInPlaceDescending(t *testing.T) {
	type rng struct{ from, to int }
	src := mkToks(20)
	ranges := []rng{{2, 4}, {7, 11}, {13, 14}, {16, 18}}
	replLens := []int{6, 3, 7, 5} // 混合净增/净减

	// 参考：逐次 replaceRange（降序）
	want := append([]Token{}, src...)
	for d := len(ranges) - 1; d >= 0; d-- {
		want = replaceRange(want, ranges[d].from, ranges[d].to, mkToks(replLens[d]))
	}

	// 原地：一次预分配 + 降序原地替换
	totalAdded := 0
	for d := range ranges {
		totalAdded += replLens[d] - (ranges[d].to - ranges[d].from)
	}
	n := len(src)
	buf := make([]Token, n+totalAdded+8)
	copy(buf, src)
	for d := len(ranges) - 1; d >= 0; d-- {
		n = replaceRangeInPlace(buf, n, ranges[d].from, ranges[d].to, mkToks(replLens[d]))
	}
	got := buf[:n]
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("降序叠加不一致\n got(%d)=%v\nwant(%d)=%v", len(got), toTexts(got), len(want), toTexts(want))
	}
}

// TestDowngradeCapacityPeak 验证容量按「净增之和」预留时，混合净增/净减的
// 降序替换不会越界，且结果与参考实现一致。覆盖 downgradeSignalFields 的
// 容量策略这一边界（净减在净增之后处理时，中间长度会高于最终长度）。
func TestDowngradeCapacityPeak(t *testing.T) {
	type rng struct{ from, to int }
	src := mkToks(20)
	// 第一个（降序时最后处理）净增 +5，其余净减，制造中间峰值。
	ranges := []rng{{2, 7}, {9, 12}, {13, 14}}
	replLens := []int{10, 2, 1} // 净增: 10-5=+5; 2-3=-1; 1-1=0

	// 参考：逐次 replaceRange（降序）
	want := append([]Token{}, src...)
	for d := len(ranges) - 1; d >= 0; d-- {
		want = replaceRange(want, ranges[d].from, ranges[d].to, mkToks(replLens[d]))
	}

	// 按净增之和预留（downgradeSignalFields 的策略）
	maxAdded := 0
	for d := range ranges {
		if added := replLens[d] - (ranges[d].to - ranges[d].from); added > 0 {
			maxAdded += added
		}
	}
	n := len(src)
	buf := make([]Token, n+maxAdded)
	copy(buf, src)
	for d := len(ranges) - 1; d >= 0; d-- {
		n = replaceRangeInPlace(buf, n, ranges[d].from, ranges[d].to, mkToks(replLens[d]))
	}
	got := buf[:n]
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("容量峰值场景不一致\n got(%d)=%v\nwant(%d)=%v", len(got), toTexts(got), len(want), toTexts(want))
	}
}

func toTexts(toks []Token) []string {
	out := make([]string, len(toks))
	for i, t := range toks {
		out[i] = t.Text
	}
	return out
}

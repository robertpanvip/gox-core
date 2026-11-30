package probe

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"reflect"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
)

// Sha256File 计算文件内容 SHA256（用于截图精确比对基线）。
func Sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 32*1024)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
		}
		if err != nil {
			if err.Error() == "EOF" {
				break
			}
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// loadRGBA 读取 PNG 为 RGBA 图像。
func loadRGBA(path string) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	rgba, ok := img.(*image.RGBA)
	if ok {
		return rgba, nil
	}
	bounds := img.Bounds()
	out := image.NewRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			out.Set(x, y, img.At(x, y))
		}
	}
	return out, nil
}

// DiffPixels 对两张 PNG 做像素级 diff。tolerance 为单通道容差（0=精确）。
// maxEntries 限制返回差异明细条数（0=只给统计）。
func DiffPixels(wantPath, gotPath string, tolerance float64, maxEntries int) DiffResult {
	r := DiffResult{Kind: DiffKindPixels}
	want, err := loadRGBA(wantPath)
	if err != nil {
		r.Error = fmt.Sprintf("读取基线 %s: %v", wantPath, err)
		return r
	}
	got, err := loadRGBA(gotPath)
	if err != nil {
		r.Error = fmt.Sprintf("读取实拍 %s: %v", gotPath, err)
		return r
	}
	wb, gb := want.Bounds(), got.Bounds()
	if wb.Dx() != gb.Dx() || wb.Dy() != gb.Dy() {
		r.Error = fmt.Sprintf("尺寸不一致: want %dx%d got %dx%d", wb.Dx(), wb.Dy(), gb.Dx(), gb.Dy())
		return r
	}
	total := wb.Dx() * wb.Dy()
	r.Total = total
	var mismatch int
	var maxDelta float64
	entries := make([]DiffEntry, 0)
	for y := 0; y < wb.Dy(); y++ {
		for x := 0; x < wb.Dx(); x++ {
			wr, wg, wbv, wa := want.At(wb.Min.X+x, wb.Min.Y+y).RGBA()
			gr, gg, gbv, ga := got.At(gb.Min.X+x, gb.Min.Y+y).RGBA()
			// RGBA() 返回 16 位，右移 8 得 8 位通道
			dr := math.Abs(float64(wr>>8) - float64(gr>>8))
			dg := math.Abs(float64(wg>>8) - float64(gg>>8))
			db := math.Abs(float64(wbv>>8) - float64(gbv>>8))
			da := math.Abs(float64(wa>>8) - float64(ga>>8))
			d := math.Max(math.Max(dr, dg), math.Max(db, da))
			if d > maxDelta {
				maxDelta = d
			}
			if d > tolerance {
				mismatch++
				if len(entries) < maxEntries {
					entries = append(entries, DiffEntry{
						Path: fmt.Sprintf("(%d,%d)", x, y),
						Want: fmt.Sprintf("rgba(%d,%d,%d,%d)", wr>>8, wg>>8, wbv>>8, wa>>8),
						Got:  fmt.Sprintf("rgba(%d,%d,%d,%d)", gr>>8, gg>>8, gbv>>8, ga>>8),
					})
				}
			}
		}
	}
	r.Mismatch = mismatch
	r.MaxDelta = maxDelta
	if total > 0 {
		r.Ratio = float64(mismatch) / float64(total)
	}
	r.Equal = mismatch == 0
	r.Entries = entries
	return r
}

// DiffTree 对两个 Snapshot 的节点树做结构级 diff（gx-name/kind/text/rect/props）。
// 只比较 Stable identity：gx-name → kind+序号 兜底。忽略纯 ID 差异（每次渲染可能不同）。
func DiffTree(want, got *Snapshot, rectTol float64) DiffResult {
	r := DiffResult{Kind: DiffKindTree}
	if want == nil || got == nil {
		r.Error = "基线或实拍 snapshot 为空"
		return r
	}
	if rectTol <= 0 {
		rectTol = 1
	}
	wantFlat := FlattenTree(want.Tree)
	gotFlat := FlattenTree(got.Tree)
	r.Total = len(wantFlat)
	entries := make([]DiffEntry, 0)
	maxEntries := 50

	indexByKey := func(nodes []*TreeNode) map[string]*TreeNode {
		m := make(map[string]*TreeNode, len(nodes))
		counter := make(map[string]int)
		for _, n := range nodes {
			key := treeKey(n)
			if dup, ok := m[key]; ok && dup != nil {
				counter[key]++
				m[fmt.Sprintf("%s#%d", key, counter[key])] = n
			} else {
				m[key] = n
			}
		}
		return m
	}
	gotIdx := indexByKey(gotFlat)

	var mismatch int
	for _, wn := range wantFlat {
		key := treeKey(wn)
		gn := gotIdx[key]
		if gn == nil {
			mismatch++
			if len(entries) < maxEntries {
				entries = append(entries, DiffEntry{Path: key, Want: "exists", Got: "missing"})
			}
			continue
		}
		if wn.Kind != gn.Kind {
			mismatch++
			if len(entries) < maxEntries {
				entries = append(entries, DiffEntry{Path: key, Want: "kind=" + wn.Kind, Got: "kind=" + gn.Kind})
			}
		}
		if wn.Text != gn.Text {
			mismatch++
			if len(entries) < maxEntries {
				entries = append(entries, DiffEntry{Path: key, Want: "text=" + wn.Text, Got: "text=" + gn.Text})
			}
		}
		if !rectNear(wn.Rect, gn.Rect, rectTol) {
			mismatch++
			if len(entries) < maxEntries {
				entries = append(entries, DiffEntry{Path: key, Want: fmtRect(wn.Rect), Got: fmtRect(gn.Rect)})
			}
		}
		for k, wv := range wn.Props {
			if gv, ok := gn.Props[k]; !ok || gv != wv {
				mismatch++
				if len(entries) < maxEntries {
					entries = append(entries, DiffEntry{Path: key + "/" + k, Want: wv, Got: gv})
				}
			}
		}
	}
	r.Mismatch = mismatch
	if r.Total > 0 {
		r.Ratio = float64(mismatch) / float64(r.Total)
	}
	r.Equal = mismatch == 0
	r.Entries = entries
	return r
}

func treeKey(n *TreeNode) string {
	if n.Name != "" {
		return "name:" + n.Name
	}
	if n.Text != "" {
		return "text:" + n.Text
	}
	return "kind:" + n.Kind
}

func rectNear(a, b *Rect, tol float64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return math.Abs(a.X-b.X) <= tol && math.Abs(a.Y-b.Y) <= tol &&
		math.Abs(a.W-b.W) <= tol && math.Abs(a.H-b.H) <= tol
}

func fmtRect(r *Rect) string {
	if r == nil {
		return "nil"
	}
	return fmt.Sprintf("rect(%.0f,%.0f,%.0f,%.0f)", r.X, r.Y, r.W, r.H)
}

// SnapshotEqual 用反射比较两个 Snapshot 的树是否完全一致（测试辅助）。
func SnapshotEqual(a, b *Snapshot) bool {
	return reflect.DeepEqual(a.Tree, b.Tree)
}

// BuildSceneFromNode 把已有 gxscene.Node 转成声明式 Scene（便于从真实 app 导出基线）。
func BuildSceneFromNode(n *gxscene.Node) SceneNode {
	s := SceneNode{}
	if n == nil {
		return s
	}
	if n.Type == gxscene.NodeText {
		s.Kind = "text"
		s.Text = n.Text
	} else {
		s.Kind = n.Kind
	}
	for k, v := range n.Props {
		if s.Props == nil {
			s.Props = make(map[string]string)
		}
		if str, ok := v.(string); ok {
			s.Props[k] = str
		} else {
			s.Props[k] = fmt.Sprint(v)
		}
	}
	for _, c := range n.Children {
		s.Children = append(s.Children, BuildSceneFromNode(c))
	}
	return s
}

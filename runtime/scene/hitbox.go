package gxscene

// HitBox 是一个节点在最近一帧中的屏幕矩形，供事件命中测试使用。
// 由后端在绘制同帧时记录，坐标与后端逻辑坐标系一致（左上角原点）。
// Clip 非零盒表示该节点受祖先 overflow 裁剪（坐标已含滚动偏移）。
//
// 本类型是后端中性的事件命中契约：Skia 后端按 CPU 绘制登记，Rust V2 后端按
// GPU 布局盒导出（见 gx_android_frame_meta）。放在 core 让宿主无需依赖任何
// 具体渲染后端即可做命中测试（点击/滚动/编辑器定位/E2E 元素定位）。
type HitBox struct {
	Node         *Node
	X, Y         float32
	W, H         float32
	ClipX, ClipY float32
	ClipW, ClipH float32
	HasClip      bool
	// cursor 属性值（""/default/pointer/text/wait...）：窗口集成层据此切换系统光标。
	Cursor string
}

// Contains 报告屏幕点 (px,py) 是否落在该矩形内（含祖先裁剪检查）。
func (b HitBox) Contains(px, py float32) bool {
	if px < b.X || px > b.X+b.W || py < b.Y || py > b.Y+b.H {
		return false
	}
	if b.HasClip && (px < b.ClipX || px > b.ClipX+b.ClipW || py < b.ClipY || py > b.ClipY+b.ClipH) {
		return false
	}
	return true
}

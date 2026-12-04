package platform

// Screen 是一块显示器。
type ScreenInfo struct {
	ID          string
	Name        string
	Bounds      Rect // 逻辑坐标下的全局矩形
	WorkArea    Rect // 可用工作区（排除任务栏 / Dock）
	ScaleFactor float64
	Primary     bool
}

// ScreenAPI 是多显示器信息契约。
type ScreenAPI interface {
	All() ([]ScreenInfo, error)
	Primary() (ScreenInfo, error)
	// Nearest 返回离给定逻辑点最近的显示器。
	Nearest(p Point) (ScreenInfo, error)
	// DIPToPhysical / PhysicalToDIP 做逻辑像素与物理像素互转。
	DIPToPhysical(p Point) (Point, error)
	PhysicalToDIP(p Point) (Point, error)
}

type noopScreen struct{}

func (noopScreen) All() ([]ScreenInfo, error)           { return nil, ErrUnsupported }
func (noopScreen) Primary() (ScreenInfo, error)         { return ScreenInfo{}, ErrUnsupported }
func (noopScreen) Nearest(Point) (ScreenInfo, error)    { return ScreenInfo{}, ErrUnsupported }
func (noopScreen) DIPToPhysical(p Point) (Point, error) { return p, ErrUnsupported }
func (noopScreen) PhysicalToDIP(p Point) (Point, error) { return p, ErrUnsupported }

type ScreenManager struct{ manager }

func (m *ScreenManager) impl() ScreenAPI {
	v, _ := m.get().(ScreenAPI)
	return v
}

func (m *ScreenManager) Set(s ScreenAPI) {
	if s == nil {
		m.set("screen", noopScreen{})
		return
	}
	m.set("screen", s)
}

func (m *ScreenManager) All() ([]ScreenInfo, error)           { return m.impl().All() }
func (m *ScreenManager) Primary() (ScreenInfo, error)         { return m.impl().Primary() }
func (m *ScreenManager) Nearest(p Point) (ScreenInfo, error)  { return m.impl().Nearest(p) }
func (m *ScreenManager) DIPToPhysical(p Point) (Point, error) { return m.impl().DIPToPhysical(p) }
func (m *ScreenManager) PhysicalToDIP(p Point) (Point, error) { return m.impl().PhysicalToDIP(p) }

// Screen 是显示器信息管理者的全局入口。
var Screen = &ScreenManager{manager{name: "screen", impl: noopScreen{}}}

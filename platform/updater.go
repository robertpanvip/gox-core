package platform

import "time"

// UpdateInfo 描述一个可用更新。
type UpdateInfo struct {
	Version     string
	Title       string
	Notes       string
	PublishedAt time.Time
	URL         string // 安装包下载地址
	Size        int64  // 字节，0 表示未知
}

// UpdateProgress 是下载进度回调参数。
type UpdateProgress struct {
	Downloaded int64
	Total      int64
	Percent    float64 // 0..100，Total 未知时为 -1
	Stage      string  // "checking" / "downloading" / "installing" / "done"
}

// Updater 是应用自动更新契约。
// 后端实现应保证：Check / Download 可在工作线程调用，Install 可能重启应用。
type UpdaterAPI interface {
	Check() (*UpdateInfo, error)
	Download(info UpdateInfo, onProgress func(UpdateProgress)) (installerPath string, err error)
	Install(installerPath string) error
}

type noopUpdater struct{}

func (noopUpdater) Check() (*UpdateInfo, error) { return nil, ErrUnsupported }
func (noopUpdater) Download(UpdateInfo, func(UpdateProgress)) (string, error) {
	return "", ErrUnsupported
}
func (noopUpdater) Install(string) error { return ErrUnsupported }

type UpdaterManager struct{ manager }

func (m *UpdaterManager) impl() UpdaterAPI {
	v, _ := m.get().(UpdaterAPI)
	return v
}

func (m *UpdaterManager) Set(u UpdaterAPI) {
	if u == nil {
		m.set("updater", noopUpdater{})
		return
	}
	m.set("updater", u)
}

func (m *UpdaterManager) Check() (*UpdateInfo, error) { return m.impl().Check() }
func (m *UpdaterManager) Download(i UpdateInfo, f func(UpdateProgress)) (string, error) {
	return m.impl().Download(i, f)
}
func (m *UpdaterManager) Install(p string) error { return m.impl().Install(p) }

// Updater 是自动更新管理者的全局入口。
var Updater = &UpdaterManager{manager{name: "updater", impl: noopUpdater{}}}

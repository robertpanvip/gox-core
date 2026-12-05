package app

import (
	"bytes"
	"path/filepath"
	"sync"
	"testing"
	"time"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	gxdownload "github.com/robertpanvip/gox-core/runtime/download"
)

// buildDownloadInst 构造带 ref / src / dest / threads / start 意图 / 进度 handler
// 的 downloader 场景树。ref(Slot 0) 建树时同步拿到 *Element 句柄；
// onDownloadProgress(Slot 1) 收到 App 回投的进度事件。
func buildDownloadInst(src, dest string, threads int, start bool, onRef func(*scene.Element), onProgress func(scene.EventContext)) *scene.Instance {
	ops := []scene.Op{
		{Code: scene.OpElem, Arg: gxdownload.Kind},
		{Code: scene.OpAttr, Key: gxdownload.PropSrc, Arg: src},
		{Code: scene.OpAttr, Key: gxdownload.PropDest, Arg: dest},
	}
	if threads > 0 {
		ops = append(ops, scene.Op{Code: scene.OpAttr, Key: gxdownload.PropThreads, Arg: gxdownload.NumString(threads)})
	}
	if start {
		ops = append(ops, scene.Op{Code: scene.OpAttr, Key: gxdownload.PropStart, Arg: "true"})
	}
	ops = append(ops,
		scene.Op{Code: scene.OpRef, Slot: 0},
		scene.Op{Code: scene.OpEvent, Key: "onDownloadProgress", Slot: 1},
		scene.Op{Code: scene.OpClose},
	)
	return scene.Render(scene.Template{Ops: ops, N: 2},
		func() any { return onRef },
		func() any { return onProgress },
	)
}

// waitDone 轮询直到 ref 句柄读到 done。
func waitDone(t *testing.T, d *scene.DownloadHandle, timeout time.Duration) scene.DownloadState {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var st scene.DownloadState
	for time.Now().Before(deadline) {
		st = d.State()
		if st.State == gxdownload.StateDone {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("下载未在 %v 内完成，状态=%+v", timeout, st)
	return st
}

// TestAppDownloadDeclarativeStart 验证：声明式 start=true 自动下载 + 落盘正确 +
// ref getDownload().State() 读到实时状态 + 进度事件经 App 回投到节点 handler。
func TestAppDownloadDeclarativeStart(t *testing.T) {
	srv, data := dlServer(t, 1024*60)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")

	var mu sync.Mutex
	progressCount := 0
	var gotEl *scene.Element

	a, err := OpenWith(WindowConfig{Title: "dl"}, &HeadlessWindow{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	inst := buildDownloadInst(srv.URL, dest, 4, true,
		func(el *scene.Element) { gotEl = el },
		func(scene.EventContext) {
			mu.Lock()
			progressCount++
			mu.Unlock()
		})
	if err := a.Render(func() any { return inst }); err != nil {
		t.Fatal(err)
	}

	if gotEl == nil {
		t.Fatal("ref 回调未拿到 Element")
	}
	d := gotEl.GetDownload()
	if d == nil {
		t.Fatal("downloader 节点应返回 DownloadHandle")
	}

	// ref 句柄读实时状态——验证 App 注入的 DownloadStater 生效。
	st := waitDone(t, d, 3*time.Second)
	if st.Total != int64(len(data)) || st.Loaded != int64(len(data)) {
		t.Fatalf("ref 读进度错: %+v", st)
	}
	if st.Threads != 4 {
		t.Fatalf("线程数应透传 4, got %d", st.Threads)
	}

	// 落盘内容校验。
	got, err := readFile(dest)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("落盘内容不一致: len=%d err=%v", len(got), err)
	}

	// 事件回投：downloader 节点的 onDownloadProgress handler 应收到进度事件。
	mu.Lock()
	defer mu.Unlock()
	if progressCount == 0 {
		t.Fatal("应收到 App 回投的进度事件，got 0")
	}
}

// TestAppDownloadRefControl 验证命令式控制真正落到引擎（而非降级写 Props）：
// 无声明式 start 时初始 idle，ref Start 被后端能力接受并真正下载。
func TestAppDownloadRefControl(t *testing.T) {
	srv, data := dlServer(t, 1024*40)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "ref.bin")

	var gotEl *scene.Element
	a, err := OpenWith(WindowConfig{Title: "dl-ref"}, &HeadlessWindow{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	inst := buildDownloadInst(srv.URL, dest, 2, false,
		func(el *scene.Element) { gotEl = el },
		func(scene.EventContext) {})
	if err := a.Render(func() any { return inst }); err != nil {
		t.Fatal(err)
	}
	if gotEl == nil {
		t.Fatal("ref 回调未拿到 Element")
	}
	d := gotEl.GetDownload()

	if st := d.State(); st.State != gxdownload.StateIdle {
		t.Fatalf("初始应 idle, got %+v", st)
	}
	// Start 被 App manager 接受 → 返回 true（降级路径会返回 false）。
	if !d.Start() {
		t.Fatal("ref Start 应被 App manager 接受（返回 true）")
	}
	waitDone(t, d, 3*time.Second)
	got, err := readFile(dest)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("命令式启动落盘内容不一致: len=%d err=%v", len(got), err)
	}
}

// TestAppDownloadManagerAccessible 验证宿主可通过 App.DownloadManager 做进阶配置。
func TestAppDownloadManagerAccessible(t *testing.T) {
	a, err := OpenWith(WindowConfig{Title: "dl-api"}, &HeadlessWindow{})
	if err != nil {
		t.Fatal(err)
	}
	if a.DownloadManager() == nil {
		t.Fatal("App.DownloadManager 应返回内置管理器")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
}

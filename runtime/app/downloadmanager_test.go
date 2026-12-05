package app

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	gxdownload "github.com/robertpanvip/gox-core/runtime/download"
)

func dlServer(t *testing.T, size int) (*httptest.Server, []byte) {
	t.Helper()
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i % 251)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", strconv.Itoa(size))
			w.WriteHeader(http.StatusOK)
			return
		}
		rng := r.Header.Get("Range")
		if rng == "" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}
		var s, e int
		if _, err := fmt.Sscanf(rng, "bytes=%d-%d", &s, &e); err != nil || s >= size {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if e >= size {
			e = size - 1
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", s, e, size))
		w.Header().Set("Content-Length", strconv.Itoa(e-s+1))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(data[s : e+1])
	}))
	return srv, data
}

func TestDownloadManagerEndToEnd(t *testing.T) {
	srv, data := dlServer(t, 1024*80)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")

	var mu sync.Mutex
	events := map[string]int{}
	mgr := NewDownloadManager(func(id scene.NodeID, name string, data map[string]any) {
		mu.Lock()
		events[name]++
		mu.Unlock()
	})
	defer mgr.Close()

	id := scene.NodeID(42)
	mgr.Configure(id, gxdownload.Options{URL: srv.URL, Dest: dest, Threads: 4})
	if !mgr.DownloadControl(id, gxdownload.ActionStart) {
		t.Fatal("Start 应返回 true")
	}
	// 轮询直到 done。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st, ok := mgr.DownloadState(id)
		if ok && st.State == gxdownload.StateDone {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st, ok := mgr.DownloadState(id)
	if !ok {
		t.Fatal("DownloadState 应 ok")
	}
	if st.State != gxdownload.StateDone {
		t.Fatalf("状态=%s", st.State)
	}
	if st.Total != int64(len(data)) || st.Loaded != int64(len(data)) {
		t.Fatalf("进度错: %+v", st)
	}

	// 文件内容校验。
	got, err := readFile(dest)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("落盘内容不一致: len=%d err=%v", len(got), err)
	}

	// 事件回投：至少收到 progress + state(done)。
	mu.Lock()
	defer mu.Unlock()
	if events["onDownloadProgress"] == 0 {
		t.Fatal("应收到进度事件")
	}
	if events["onDownloadState"] == 0 {
		t.Fatal("应收到状态事件")
	}
}

func TestDownloadManagerSinkFactory(t *testing.T) {
	// 验证 SetSinkFactory 注入的落盘 sink 真正被任务使用：顺序 sink 的 Commit
	// 被调用，目标文件由 sink 决定（不落磁盘）。
	srv, _ := dlServer(t, 1024*20)
	defer srv.Close()

	var mu sync.Mutex
	var committed int
	var written int
	factory := func() gxdownload.Sink { return &countSink{
		onCommit: func() { mu.Lock(); committed++; mu.Unlock() },
		onWrite:  func(n int) { mu.Lock(); written += n; mu.Unlock() },
	} }

	mgr := NewDownloadManager(nil)
	mgr.SetSinkFactory(factory)
	defer mgr.Close()

	id := scene.NodeID(77)
	mgr.Configure(id, gxdownload.Options{URL: srv.URL, Dest: "virtual.bin", Threads: 4})
	if !mgr.DownloadControl(id, gxdownload.ActionStart) {
		t.Fatal("Start 应返回 true")
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st, ok := mgr.DownloadState(id)
		if ok && st.State == gxdownload.StateDone {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st, _ := mgr.DownloadState(id)
	if st.State != gxdownload.StateDone {
		t.Fatalf("状态=%s err=%s", st.State, st.ErrorMsg)
	}
	mu.Lock()
	defer mu.Unlock()
	if committed != 1 {
		t.Fatalf("sink.Commit 应调用 1 次，实际 %d", committed)
	}
	if written <= 0 {
		t.Fatal("sink 应收到写入")
	}
	// 未注入 factory 时默认 fileSink 会在 dest 落盘；这里用了 seq sink，不应有文件。
	if _, err := readFile("virtual.bin"); err == nil {
		t.Fatal("注入 sink 后不应走默认文件落盘")
	}
}

// countSink 是只计数的顺序 sink，用于验证工厂注入。
type countSink struct {
	onCommit func()
	onWrite  func(int)
}

func (s *countSink) Mode() gxdownload.SinkMode { return gxdownload.SinkSequential }
func (s *countSink) Name() string               { return "count" }
func (s *countSink) Prepare(string, int64) error { return nil }
func (s *countSink) WriteAt([]byte, int64) (int, error) {
	return 0, gxdownload.ErrNoRandomWrite
}
func (s *countSink) Write(p []byte) (int, error) {
	s.onWrite(len(p))
	return len(p), nil
}
func (s *countSink) LoadMeta() ([]byte, bool) { return nil, false }
func (s *countSink) SaveMeta([]byte) error    { return nil }
func (s *countSink) Commit() error {
	s.onCommit()
	return nil
}
func (s *countSink) Abort() error { return nil }

func TestDownloadManagerRejectsUnknownNode(t *testing.T) {
	mgr := NewDownloadManager(nil)
	id := scene.NodeID(999)
	if mgr.DownloadControl(id, gxdownload.ActionStart) {
		t.Fatal("未 Configure 的节点 Start 应 false")
	}
	if _, ok := mgr.DownloadState(id); ok {
		t.Fatal("未知节点 DownloadState 应 ok=false")
	}
}

func readFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

package download

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// rangeServer 起一个支持 HEAD + Range 的测试服务器，内容为 0..size-1 的可校验字节。
func rangeServer(t *testing.T, size int, delayPerReq time.Duration) (*httptest.Server, []byte) {
	t.Helper()
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i % 251)
	}
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		mu.Lock()
		time.Sleep(delayPerReq)
		mu.Unlock()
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
		// 解析 bytes=start-end
		var start, end int
		if _, err := fmt.Sscanf(rng, "bytes=%d-%d", &start, &end); err != nil || start < 0 || start >= size {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if end >= size {
			end = size - 1
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(data[start : end+1])
	}))
	return srv, data
}

func TestDownloadSingleThread(t *testing.T) {
	srv, data := rangeServer(t, 1024*100, 0)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")
	task := NewTask(Options{URL: srv.URL, Dest: dest, Threads: 1})
	task.Start()
	task.Wait()
	if st, _, _ := task.State(); st != StateDone {
		t.Fatalf("state=%s err=%v", st, task.Err())
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, data) {
		t.Fatalf("内容不一致: got %d bytes want %d", len(got), len(data))
	}
}

func TestDownloadMultiThread(t *testing.T) {
	srv, data := rangeServer(t, 1024*500, 0)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")
	var mu sync.Mutex
	var last Progress
	task := NewTask(Options{
		URL: srv.URL, Dest: dest, Threads: 8,
		OnProgress: func(p Progress) { mu.Lock(); last = p; mu.Unlock() },
	})
	task.Start()
	task.Wait()
	if st, _, _ := task.State(); st != StateDone {
		t.Fatalf("state=%s err=%v", st, task.Err())
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, data) {
		t.Fatalf("多线程内容不一致: got %d want %d", len(got), len(data))
	}
	mu.Lock()
	p := last
	mu.Unlock()
	if p.Total != int64(len(data)) || p.Loaded != int64(len(data)) {
		t.Fatalf("进度统计错: %+v", p)
	}
	if p.Threads != 8 {
		t.Fatalf("线程数=%d", p.Threads)
	}
}

func TestDownloadResume(t *testing.T) {
	// 每请求 20ms 延迟，确保 Cancel 时还有未完成分片。
	srv, data := rangeServer(t, 1024*400, 20*time.Millisecond)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")

	// 第一次：启动后立刻取消，制造部分进度。
	t1 := NewTask(Options{URL: srv.URL, Dest: dest, Threads: 4})
	t1.Start()
	// 等到至少有一部分进度。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, loaded, _ := t1.State()
		if loaded > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	t1.Cancel()
	t1.Wait()
	if st, _, _ := t1.State(); st != StateCanceled {
		t.Fatalf("第一次应 canceled, got %s", st)
	}
	_, loadedBefore, _ := t1.State()

	// 确认 .part 与元数据存在。
	if _, err := os.Stat(dest + ".part"); err != nil {
		t.Fatalf(".part 应存在: %v", err)
	}
	meta, err := os.ReadFile(dest + ".part.json")
	if err != nil {
		t.Fatalf("断点元数据应存在: %v", err)
	}
	var pf progressFile
	if json.Unmarshal(meta, &pf) != nil || pf.Total <= 0 {
		t.Fatalf("断点元数据应含总大小: %s", meta)
	}

	// 第二次：新任务从断点续传——prepare 后初始 loaded 应接近取消时的进度，
	// 而非从 0 重下。用 OnProgress 捕获首次上报。
	var firstLoaded int64
	var once sync.Once
	t2 := NewTask(Options{
		URL: srv.URL, Dest: dest, Threads: 4,
		OnProgress: func(p Progress) { once.Do(func() { firstLoaded = p.Loaded }) },
	})
	t2.Start()
	t2.Wait()
	if firstLoaded < loadedBefore*80/100 {
		t.Fatalf("续传未接续：首次进度=%d 取消时=%d", firstLoaded, loadedBefore)
	}
	if st, _, _ := t2.State(); st != StateDone {
		t.Fatalf("续传后应 done, got %s err=%v", st, t2.Err())
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, data) {
		t.Fatalf("续传内容不一致: got %d want %d", len(got), len(data))
	}
}

func TestDownloadPauseResume(t *testing.T) {
	// 每请求 20ms 延迟，给暂停留出窗口。
	srv, data := rangeServer(t, 1024*300, 20*time.Millisecond)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")
	task := NewTask(Options{URL: srv.URL, Dest: dest, Threads: 1})
	task.Start()
	// 等到 running。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st, _, _ := task.State(); st == StateRunning {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	task.Pause()
	if st, _, _ := task.State(); st != StatePaused {
		t.Fatalf("暂停后 state=%s", st)
	}
	_, loadedAtPause, _ := task.State()
	time.Sleep(80 * time.Millisecond)
	_, loadedLater, _ := task.State()
	// 暂停期间允许极小的在途写完，但不应持续增长很多。
	if loadedLater-loadedAtPause > 64*1024 {
		t.Fatalf("暂停期间仍在下载: %d -> %d", loadedAtPause, loadedLater)
	}
	task.Resume()
	task.Wait()
	if st, _, _ := task.State(); st != StateDone {
		t.Fatalf("恢复后应 done, got %s err=%v", st, task.Err())
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, data) {
		t.Fatalf("暂停恢复内容不一致: got %d want %d", len(got), len(data))
	}
}

func TestDownloadCancel(t *testing.T) {
	srv, _ := rangeServer(t, 1024*500, 30*time.Millisecond)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")
	task := NewTask(Options{URL: srv.URL, Dest: dest, Threads: 2})
	task.Start()
	// 等到 running。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st, _, _ := task.State(); st == StateRunning {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	task.Cancel()
	task.Wait()
	if st, _, _ := task.State(); st != StateCanceled {
		t.Fatalf("取消后 state=%s", st)
	}
	// 取消后目标文件不应存在（仍是 .part）。
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("取消后不应生成目标文件")
	}
	task.Cancel() // 幂等
}

func TestPlanChunks(t *testing.T) {
	cs := planChunks(1000, 4, 1000)
	if len(cs) != 4 {
		t.Fatalf("分片数=%d", len(cs))
	}
	var total int64
	for i, c := range cs {
		if c.Index != i {
			t.Fatalf("索引错: %+v", c)
		}
		total += c.End - c.Start + 1
	}
	if total != 1000 {
		t.Fatalf("分片覆盖字节=%d", total)
	}
	// 未知大小：单片。
	cs2 := planChunks(0, 4, 1000)
	if len(cs2) != 1 {
		t.Fatalf("未知大小应单片, got %d", len(cs2))
	}
}

func TestDownloadUnknownSize(t *testing.T) {
	// 服务器不返回 Content-Length（分块传输），走流式下载。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", "0")
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Transfer-Encoding", "chunked")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("hello unknown size stream"))
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")
	task := NewTask(Options{URL: srv.URL, Dest: dest, Threads: 4})
	task.Start()
	task.Wait()
	if st, _, _ := task.State(); st != StateDone {
		t.Fatalf("state=%s err=%v", st, task.Err())
	}
	got, _ := os.ReadFile(dest)
	if !strings.Contains(string(got), "hello unknown size stream") {
		t.Fatalf("流式内容错: %q", got)
	}
}

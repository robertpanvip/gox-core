package download

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// 忽略 Range 且节流输出的测试服务器：GET 始终 200 + 完整文件，每次写 small 块并
// 短暂 sleep，使下载持续足够长时间以便在途 Pause/Resume。
func rangeIgnoredThrottledServer(t *testing.T, data []byte, slice int, delay time.Duration) *httptest.Server {
	t.Helper()
	size := len(data)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", strconv.Itoa(size))
			w.WriteHeader(http.StatusOK)
			return
		}
		// 故意忽略 Range：返回 200 + 完整文件。
		w.Header().Set("Content-Length", strconv.Itoa(size))
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		for off := 0; off < size; off += slice {
			end := off + slice
			if end > size {
				end = size
			}
			_, _ = w.Write(data[off:end])
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(delay)
		}
	}))
}

// 评审第二轮复核残留 #2：服务端忽略 Range 进入 fallback 后，读取循环未检查
// t.paused 与 ctx.Err()，导致 Pause() 不生效、进度仍持续增长。
func TestAudit_FallbackPauseStopsProgress(t *testing.T) {
	data := make([]byte, 256<<10)
	for i := range data {
		data[i] = byte(i % 251)
	}
	// 8KiB / 2ms → 约 64ms 传完？实际 256KiB/8KiB=32 次 * 2ms=64ms，太短。
	// 用 4KiB / 6ms → 64 次 * 6ms ≈ 384ms，足够在途暂停。
	srv := rangeIgnoredThrottledServer(t, data, 4<<10, 6*time.Millisecond)
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "out.bin")
	// 单线程 + 大分片：确保只有一个 worker 走 fallback 读完整响应体。
	task := NewTask(Options{URL: srv.URL, Dest: dest, Threads: 1, ChunkSize: 1 << 20})
	task.Start()

	// 等进入 running 且已下载一部分（但尚未完成）。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st, loaded, total := task.State()
		if st == StateRunning && loaded > 0 && loaded < total {
			break
		}
		if st == StateDone || st == StateError {
			t.Fatalf("下载过早结束: state=%s err=%v", st, task.Err())
		}
		time.Sleep(5 * time.Millisecond)
	}
	st, loaded, _ := task.State()
	if st != StateRunning || loaded <= 0 {
		t.Fatalf("未在下载中途进入 running: state=%s loaded=%d", st, loaded)
	}

	task.Pause()
	// 给在途的一次 body.Read 留出完成时间，再采样。
	time.Sleep(40 * time.Millisecond)
	_, pausedLoaded, _ := task.State()
	if state, _, _ := task.State(); state != StatePaused {
		t.Fatalf("Pause 后状态应为 paused，实际 %s", state)
	}
	time.Sleep(180 * time.Millisecond)
	_, afterWait, _ := task.State()
	if afterWait != pausedLoaded {
		t.Fatalf("暂停期间进度仍在增长（fallback 未遵守暂停语义）: paused=%d afterWait=%d", pausedLoaded, afterWait)
	}

	task.Resume()
	task.Wait()
	if st, _, _ := task.State(); st != StateDone {
		t.Fatalf("恢复后未正常完成: state=%s err=%v", st, task.Err())
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, data) {
		t.Fatalf("暂停恢复后内容损坏: got %d 字节 want %d 字节", len(got), len(data))
	}
}

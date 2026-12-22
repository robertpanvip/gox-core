package download

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// 本文件复现全仓库审查第一轮提出的两个下载问题：
//  #5 服务端忽略 Range 返回 200 时，分片降级写错目标文件位置，导致内容损坏；
//  #6 Start() 后立即 Cancel() 存在启动竞态，取消未生效、状态被覆盖、甚至提交文件。

// TestAudit_RangeIgnoredFallback 服务端故意忽略 Range（始终 200 + 完整文件），
// 多线程下载后逐字节对比原始内容。当前实现多个 worker 都从响应体偏移 0 写，
// 会重复覆盖文件前部、后部为空——内容必然不一致。
func TestAudit_RangeIgnoredFallback(t *testing.T) {
	data := make([]byte, 256*1024)
	for i := range data {
		data[i] = byte(i % 251)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
			return
		}
		// 故意忽略 Range 请求，始终返回 200 + 完整文件。
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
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
	if !bytes.Equal(got, data) {
		diff := -1
		for i := 0; i < len(got) && i < len(data); i++ {
			if got[i] != data[i] {
				diff = i
				break
			}
		}
		t.Fatalf("忽略 Range 降级后内容损坏: got %d 字节 want %d 字节, 首个差异 @%d", len(got), len(data), diff)
	}
	// 每个分片只统计自己区间写入的字节，累计 loaded 必须等于总大小。
	// 修复前 chunk1 从响应体偏移 0 计 Done，统计会错乱（远小于或以负数回退）。
	if _, loaded, total := task.State(); loaded != total {
		t.Fatalf("忽略 Range 降级后 loaded 统计错: loaded=%d total=%d", loaded, total)
	}
}

// TestAudit_RangeIgnoredFallbackWriteOffset 白盒验证：忽略 Range 时各分片只写
// 自己的 [Start, End] 区间，绝不从偏移 0 覆盖他人区域。用记录写入偏移的包装
// sink 统计每个字节偏移被写的次数——修复前 chunk1 从偏移 0 写完整前缀，导致
// 前 64KiB 被写两次、后 64KiB 无人写；修复后每个偏移恰好写一次。
func TestAudit_RangeIgnoredFallbackWriteOffset(t *testing.T) {
	const total = 128 << 10
	data := make([]byte, total)
	for i := range data {
		data[i] = byte(i % 251)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK) // 忽略 Range
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	var mu sync.Mutex
	writeCount := make([]int, total)
	tracking := &offsetTrackingSink{
		Sink: NewFileSink(),
		onWriteAt: func(off int64, n int) {
			mu.Lock()
			for i := int(off); i < int(off)+n && i < total; i++ {
				if i >= 0 {
					writeCount[i]++
				}
			}
			mu.Unlock()
		},
	}
	dest := filepath.Join(t.TempDir(), "out.bin")
	task := NewTask(Options{URL: srv.URL, Dest: dest, Threads: 2, ChunkSize: 64 << 10, SinkFactory: func() Sink { return tracking }})
	task.Start()
	task.Wait()
	if st, _, _ := task.State(); st != StateDone {
		t.Fatalf("state=%s err=%v", st, task.Err())
	}
	mu.Lock()
	defer mu.Unlock()
	bad := 0
	for _, c := range writeCount {
		if c != 1 {
			bad++
		}
	}
	if bad > 0 {
		t.Fatalf("忽略 Range 降级写入位置错误：%d/%d 字节偏移写入次数 != 1", bad, total)
	}
}

// offsetTrackingSink 包装任意 Sink，记录每次 WriteAt 的偏移与长度。
type offsetTrackingSink struct {
	Sink
	onWriteAt func(off int64, n int)
}

func (s *offsetTrackingSink) WriteAt(p []byte, off int64) (int, error) {
	n, err := s.Sink.WriteAt(p, off)
	if err == nil && s.onWriteAt != nil {
		s.onWriteAt(off, n)
	}
	return n, err
}

// TestAudit_CancelImmediatelyAfterStart Start 后立即 Cancel。当前实现里 run()
// 才创建 cancel、且 setState(Running) 会覆盖已设的 canceled 终态，导致取消失效。
// 重复多次稳定命中竞态；同时 -race 下能抓到 t.cancel 读写的 data race。
func TestAudit_CancelImmediatelyAfterStart(t *testing.T) {
	srv, _ := rangeServer(t, 128*1024, 3*time.Millisecond)
	defer srv.Close()
	failures := 0
	const rounds = 20
	for i := 0; i < rounds; i++ {
		dest := filepath.Join(t.TempDir(), "out.bin")
		task := NewTask(Options{URL: srv.URL, Dest: dest, Threads: 2})
		task.Start()
		task.Cancel()
		task.Wait()
		st, _, _ := task.State()
		if st != StateCanceled {
			failures++
		}
		if _, err := os.Stat(dest); err == nil {
			// 取消后不应提交目标文件。
			failures++
		}
	}
	if failures > 0 {
		t.Fatalf("立即 Cancel 有 %d/%d 次失效（状态非 canceled 或目标文件被提交）", failures, rounds)
	}
}

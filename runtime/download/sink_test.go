package download

import (
	"bytes"
	"sync"
	"testing"
	"time"
)

// memSink 是顺序内存 sink：记录写入序列与生命周期调用，供协议测试断言。
// 它模拟 StreamSaver 的行为——只接受 Write（顺序），WriteAt 不被调用。
type memSink struct {
	mu          sync.Mutex
	mode        SinkMode
	name        string
	buf         bytes.Buffer
	prepared    bool
	committed   bool
	aborted     bool
	metaSaved   int
	writeAtCall int
	writeCalls  int
}

func newMemSink(mode SinkMode) *memSink { return &memSink{mode: mode} }

func (s *memSink) Mode() SinkMode { return s.mode }
func (s *memSink) Name() string   { return s.name }
func (s *memSink) Prepare(dest string, total int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.name = dest
	s.prepared = true
	return nil
}
func (s *memSink) WriteAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writeAtCall++
	return 0, ErrNoRandomWrite
}
func (s *memSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writeCalls++
	return s.buf.Write(p)
}
func (s *memSink) LoadMeta() ([]byte, bool) { return nil, false }
func (s *memSink) SaveMeta([]byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.metaSaved++
	return nil
}
func (s *memSink) Commit() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.committed = true
	return nil
}
func (s *memSink) Abort() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.aborted = true
	return nil
}

// randomMemSink 支持随机偏移写（模拟本地文件 sink）。
type randomMemSink struct {
	*memSink
	store []byte
}

func (s *randomMemSink) WriteAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writeAtCall++
	copy(s.store[off:], p)
	return len(p), nil
}

// TestSequentialSink 验证顺序 sink 路径：多线程请求退化为单连接顺序写，
// WriteAt 不被调用，Commit 被调用，落盘内容完整。
func TestSequentialSink(t *testing.T) {
	srv, data := rangeServer(t, 1024*120, 0)
	defer srv.Close()

	sink := newMemSink(SinkSequential)
	task := NewTask(Options{
		URL: srv.URL, Dest: "remote.bin", Threads: 8, // 请求 8 线程，顺序 sink 应忽略
		SinkFactory: func() Sink { return sink },
	})
	task.Start()
	task.Wait()
	if st, _, _ := task.State(); st != StateDone {
		t.Fatalf("state=%s err=%v", st, task.Err())
	}
	if !bytes.Equal(sink.buf.Bytes(), data) {
		t.Fatalf("顺序落盘内容不一致: got %d want %d", sink.buf.Len(), len(data))
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.writeAtCall != 0 {
		t.Fatalf("顺序 sink 不应收到 WriteAt，实际 %d 次", sink.writeAtCall)
	}
	if sink.writeCalls == 0 {
		t.Fatal("顺序 sink 应收到 Write")
	}
	if !sink.prepared || !sink.committed {
		t.Fatalf("生命周期错: prepared=%v committed=%v", sink.prepared, sink.committed)
	}
	if sink.aborted {
		t.Fatal("成功下载不应 Abort")
	}
}

// TestRandomSink 验证随机 sink 仍走多线程 WriteAt（分片），保持既有行为。
func TestRandomSink(t *testing.T) {
	srv, data := rangeServer(t, 1024*200, 0)
	defer srv.Close()

	rw := &randomMemSink{memSink: newMemSink(SinkRandom), store: make([]byte, len(data))}
	task := NewTask(Options{
		URL: srv.URL, Dest: "local.bin", Threads: 4, ChunkSize: 32 * 1024,
		SinkFactory: func() Sink { return rw },
	})
	task.Start()
	task.Wait()
	if st, _, _ := task.State(); st != StateDone {
		t.Fatalf("state=%s err=%v", st, task.Err())
	}
	rw.mu.Lock()
	defer rw.mu.Unlock()
	if rw.writeAtCall == 0 {
		t.Fatal("随机 sink 应收到 WriteAt")
	}
	if !bytes.Equal(rw.store, data) {
		t.Fatal("随机写内容不一致")
	}
	if !rw.committed {
		t.Fatal("随机 sink 应 Commit")
	}
}

// TestSinkAbortOnCancel 验证取消时顺序 sink 收到 Abort（取消浏览器流）。
func TestSinkAbortOnCancel(t *testing.T) {
	srv, _ := rangeServer(t, 1024*400, 30*time.Millisecond)
	defer srv.Close()

	sink := newMemSink(SinkSequential)
	task := NewTask(Options{
		URL: srv.URL, Dest: "remote.bin", Threads: 4,
		SinkFactory: func() Sink { return sink },
	})
	task.Start()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st, _, _ := task.State(); st == StateRunning {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	task.Cancel()
	task.Wait()
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if !sink.aborted {
		t.Fatal("取消后顺序 sink 应收到 Abort")
	}
	if sink.committed {
		t.Fatal("取消后不应 Commit")
	}
}

// TestSinkFactoryPerTask 验证工厂为每个任务产出独立 sink（不共享状态）。
func TestSinkFactoryPerTask(t *testing.T) {
	srv, _ := rangeServer(t, 4096, 0)
	defer srv.Close()
	var mu sync.Mutex
	var sinks []*memSink
	factory := func() Sink {
		s := newMemSink(SinkSequential)
		mu.Lock()
		sinks = append(sinks, s)
		mu.Unlock()
		return s
	}
	for i := 0; i < 2; i++ {
		task := NewTask(Options{URL: srv.URL, Dest: "x.bin", SinkFactory: factory})
		task.Start()
		task.Wait()
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sinks) != 2 {
		t.Fatalf("工厂应被调用 2 次，实际 %d", len(sinks))
	}
	if sinks[0] == sinks[1] {
		t.Fatal("两次任务不应共享同一 sink")
	}
}

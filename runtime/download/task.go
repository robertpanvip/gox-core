package download

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// 下载状态（事件 text / ref State 共用）。
const (
	StateIdle      = "idle"
	StateResolving = "resolving"
	StateRunning   = "running"
	StatePaused    = "paused"
	StateDone      = "done"
	StateError     = "error"
	StateCanceled  = "canceled"
)

// 事件类型。
const (
	EventProgress = "downloadprogress"
	EventState    = "downloadstate"
	EventError    = "downloaderror"
)

// Progress 是一次进度事件载荷（JSON）。
type Progress struct {
	Loaded    int64   `json:"loaded"`    // 已下载字节
	Total     int64   `json:"total"`     // 总字节（未知为 0）
	Speed     float64 `json:"speed"`     // 瞬时速度 bytes/s
	Percent   float64 `json:"percent"`   // 0..100（Total 未知为 0）
	Threads   int     `json:"threads"`   // 当前线程数
	Remaining float64 `json:"remaining"` // 预计剩余秒（未知为 0）
}

func EncodeProgress(p Progress) string {
	b, _ := json.Marshal(p)
	return string(b)
}

func DecodeProgress(s string) (Progress, bool) {
	var p Progress
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		return Progress{}, false
	}
	return p, true
}

// Options 是下载任务参数。
type Options struct {
	// URL 直链（http/https；引擎不支持 FTP）。P2P 链接请先用 ResolveURL 转换。
	URL string
	// Dest 目标文件路径（含文件名）。为空时从 URL/Content-Disposition 推断到当前目录。
	Dest string
	// Threads 并发线程数。<=0 默认 4；自动钳制到 [1,32]。
	Threads int
	// ChunkSize 每片大小（字节）。<=0 默认 4MiB。仅影响分片调度粒度。
	ChunkSize int64
	// Header 自定义请求头（如 Authorization/User-Agent）。
	Header map[string]string
	// Client 自定义 http.Client。nil 用默认（30s 超时、禁用压缩以便 Range）。
	Client *http.Client
	// SinkFactory 落盘 sink 工厂。每次 Start 调用一次创建独立 sink。
	// nil 用默认 fileSink（本地文件随机写 + 断点续传 + 原子重命名）。
	// Web 后端注入 StreamSaver sink；桌面/headless 不注入即保持原行为。
	SinkFactory func() Sink
	// OnProgress 进度事件回调（后台线程调用，宿主负责投递 UI 线程）。
	OnProgress func(Progress)
	// OnState 状态变更回调（参数见 State* 常量）。
	OnState func(string)
	// OnError 错误回调。
	OnError func(error)
}

func (o *Options) normalize() {
	if o.Threads <= 0 {
		o.Threads = 4
	}
	if o.Threads > 32 {
		o.Threads = 32
	}
	if o.ChunkSize <= 0 {
		o.ChunkSize = 4 << 20
	}
}

// chunk 是一个下载分片。
type chunk struct {
	Index int   `json:"i"`
	Start int64 `json:"s"`
	End   int64 `json:"e"` // 含端点
	Done  int64 `json:"d"` // 已下载字节（从 Start 起算）
}

// progressFile 是断点续传元数据。
type progressFile struct {
	URL    string  `json:"url"`
	Total  int64   `json:"total"`
	Chunks []chunk `json:"chunks"`
}

// Task 是一次下载任务。线程安全。
type Task struct {
	mu         sync.RWMutex
	opts       Options
	state      string
	total      int64
	loaded     int64
	chunks     []chunk
	sink       Sink   // 落盘后端；nil 时用 fileSink
	sequential bool   // sink.Mode()==SinkSequential：强制单连接顺序写
	destPath   string // 目标名（来自 sink.Name()，用于进度/日志）

	cancel       context.CancelFunc
	pauseCh      chan struct{}
	paused       atomic.Bool
	terminalOnce sync.Once // 终态只设一次（done/error/canceled 竞争）
	closeOnce    sync.Once // doneCh 只关一次，由 run 的 defer 统一关闭
	doneCh       chan struct{}
	err          error

	// 速度统计
	speedMu    sync.Mutex
	lastLoaded int64
	lastSample time.Time
	instSpeed  float64
	startedAt  time.Time // 下载开始时刻，供快速下载时平均速度兜底
}

// NewTask 创建任务（不启动）。
func NewTask(opts Options) *Task {
	opts.normalize()
	// 回调兜底为空函数：调用方无需判空，避免 nil 解引用。
	if opts.OnProgress == nil {
		opts.OnProgress = func(Progress) {}
	}
	if opts.OnState == nil {
		opts.OnState = func(string) {}
	}
	if opts.OnError == nil {
		opts.OnError = func(error) {}
	}
	return &Task{
		opts:    opts,
		state:   StateIdle,
		pauseCh: make(chan struct{}),
		doneCh:  make(chan struct{}),
	}
}

// sinkFor 返回本次任务使用的落盘 sink（工厂每次调用产出独立实例）。
func (t *Task) sinkFor() Sink {
	if t.opts.SinkFactory != nil {
		if s := t.opts.SinkFactory(); s != nil {
			return s
		}
	}
	return NewFileSink()
}

// State 返回当前状态与进度快照。
func (t *Task) State() (state string, loaded, total int64) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.state, t.loaded, t.total
}

// Err 返回任务错误（若有）。
func (t *Task) Err() error {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.err
}

// isTerminal 报告状态是否为终态（不可再迁移）。
func isTerminal(s string) bool {
	return s == StateDone || s == StateError || s == StateCanceled
}

// setState 更新状态并回调。终态不可被覆盖——防止 Start 后立即 Cancel 时，
// run 内部的 setState(Running) 把已设的 canceled 终态改回 running。
func (t *Task) setState(s string) {
	t.mu.Lock()
	if isTerminal(t.state) {
		t.mu.Unlock()
		return
	}
	t.state = s
	t.mu.Unlock()
	t.opts.OnState(s)
}

// cancelCtx 在锁保护下读取取消函数（Start 写、Cancel/finish 读，避免 data race）。
func (t *Task) cancelCtx() context.CancelFunc {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.cancel
}

// Start 启动下载（异步，立即返回）。重复调用无效。
// context/cancel 在此同步创建并保存，再启动 goroutine——保证 Start 返回后 Cancel
// 立即调用能取到 cancel 并真正取消；否则 run 尚未设置 cancel 时 Cancel 会空转。
func (t *Task) Start() {
	t.mu.Lock()
	if t.state != StateIdle {
		t.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel = cancel
	t.state = StateResolving
	t.mu.Unlock()
	go t.run(ctx)
}

// Pause 暂停下载。仅在 running 状态有效。
func (t *Task) Pause() {
	t.mu.Lock()
	if t.state != StateRunning {
		t.mu.Unlock()
		return
	}
	t.state = StatePaused
	t.mu.Unlock()
	if t.paused.CompareAndSwap(false, true) {
		// worker 在每片读写间隙检测 paused；不关闭 pauseCh（可恢复）。
	}
	t.opts.OnState(StatePaused)
}

// Resume 恢复下载。仅在 paused 状态有效。
func (t *Task) Resume() {
	t.mu.Lock()
	if t.state != StatePaused {
		t.mu.Unlock()
		return
	}
	t.state = StateRunning
	t.mu.Unlock()
	t.paused.Store(false)
	t.opts.OnState(StateRunning)
}

// Cancel 取消下载（不可恢复）。幂等。
// 只设置 canceled 终态并触发 context 取消；doneCh 由 run 退出时的 defer 关闭。
func (t *Task) Cancel() {
	t.terminalOnce.Do(func() {
		t.mu.Lock()
		alreadyDone := isTerminal(t.state)
		if alreadyDone {
			t.mu.Unlock()
			return
		}
		wasIdle := t.state == StateIdle
		t.state = StateCanceled
		cancel := t.cancel
		t.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		t.opts.OnState(StateCanceled)
		// Start 之前就取消：不会有 run 来关闭 doneCh，这里显式关闭，避免 Wait 永久阻塞。
		if wasIdle {
			t.closeDone()
		}
	})
}

// Wait 阻塞直到任务进入终态（done/error/canceled）。
func (t *Task) Wait() {
	<-t.doneCh
}

// finish 进入终态（幂等）。doneCh 由 run 的 defer 关闭，不在这里关。
func (t *Task) finish(state string, err error) {
	t.terminalOnce.Do(func() {
		if cancel := t.cancelCtx(); cancel != nil {
			cancel()
		}
		t.mu.Lock()
		t.state = state
		t.err = err
		t.mu.Unlock()
		t.opts.OnState(state)
		if err != nil {
			t.opts.OnError(err)
		}
	})
}

// closeDone 关闭 doneCh（幂等），由 run 的 defer 调用。
func (t *Task) closeDone() {
	t.closeOnce.Do(func() { close(t.doneCh) })
}

// run 是下载主流程。ctx/cancel 由 Start 同步创建并传入，避免启动竞态。
func (t *Task) run(ctx context.Context) {
	defer func() {
		if cancel := t.cancelCtx(); cancel != nil {
			cancel()
		}
		// 非成功终态统一放弃落盘：顺序 sink 取消流，随机 sink 保留 .part 供续传。
		t.mu.RLock()
		st := t.state
		t.mu.RUnlock()
		if st != StateDone {
			t.abort()
		}
		t.closeDone() // run 一旦退出即表示任务结束，无条件唤醒 Wait
	}()

	if err := t.prepare(ctx); err != nil {
		t.finish(StateError, err)
		return
	}
	t.mu.Lock()
	t.startedAt = time.Now()
	t.mu.Unlock()
	t.setState(StateRunning)

	// 启动 worker 池。
	var wg sync.WaitGroup
	var firstErr error
	var errOnce sync.Once
	taskCh := make(chan int, len(t.chunks))
	for i := range t.chunks {
		taskCh <- i
	}
	close(taskCh)

	workers := t.opts.Threads
	if workers > len(t.chunks) {
		workers = len(t.chunks)
	}
	if workers <= 0 {
		workers = 1
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range taskCh {
				if ctx.Err() != nil {
					return
				}
				if err := t.downloadChunk(ctx, idx); err != nil {
					if ctx.Err() == nil {
						errOnce.Do(func() { firstErr = err })
					}
					return
				}
			}
		}()
	}

	// 进度上报循环（每 200ms 采样）。用独立 stop 信号退出——不能只靠
	// ctx.Done()，因为 run 返回前的 <-progressDone 会先于 defer cancel() 执行。
	ticker := time.NewTicker(200 * time.Millisecond)
	stopProgress := make(chan struct{})
	progressDone := make(chan struct{})
	go func() {
		defer close(progressDone)
		for {
			select {
			case <-ctx.Done():
				return
			case <-stopProgress:
				return
			case <-ticker.C:
				t.reportProgress()
				t.saveProgress() // 定期落盘断点元数据，进程崩溃也能续传
			}
		}
	}()

	wg.Wait()
	ticker.Stop()
	close(stopProgress)
	<-progressDone

	if ctx.Err() != nil {
		// Cancel 已设 canceled 终态；其他取消原因（如外部 ctx 超时）在此兜底。
		t.mu.Lock()
		st := t.state
		t.mu.Unlock()
		if st != StateCanceled && st != StateDone && st != StateError {
			t.finish(StateCanceled, nil)
		}
		return
	}
	if firstErr != nil {
		t.finish(StateError, firstErr)
		return
	}

	// 合并：.part → 目标文件（原子重命名）。
	if err := t.commit(); err != nil {
		t.finish(StateError, err)
		return
	}
	t.reportProgress()
	t.finish(StateDone, nil)
}

// prepare 探测大小、创建 sink、规划分片、读取断点元数据。
func (t *Task) prepare(ctx context.Context) error {
	client := t.client()

	// 推断目标名（ sinks 自行决定如何解释：本地当路径，Web 当下载文件名）。
	dest := t.opts.Dest
	if dest == "" {
		dest = inferFileName(t.opts.URL)
	}

	// HEAD 探测总大小与 Range 支持。
	req, _ := http.NewRequestWithContext(ctx, http.MethodHead, t.opts.URL, nil)
	t.applyHeader(req)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("gx/download: HEAD 失败: %w", err)
	}
	total := resp.ContentLength
	acceptRanges := strings.EqualFold(resp.Header.Get("Accept-Ranges"), "bytes")
	resp.Body.Close()

	// HEAD 拿不到大小时尝试 GET Range: bytes=0-0 从 Content-Range 解析。
	if total <= 0 {
		total, acceptRanges = probeRange(client, ctx, t.opts.URL, t.opts.Header)
	}

	// 创建并准备落盘 sink。
	sink := t.sinkFor()
	if err := sink.Prepare(dest, total); err != nil {
		return err
	}
	sequential := sink.Mode() == SinkSequential
	t.mu.Lock()
	t.sink = sink
	t.sequential = sequential
	t.total = total
	t.destPath = sink.Name()
	t.mu.Unlock()
	_ = acceptRanges // 顺序模式一律整段 GET；随机模式用 Range（服务端忽略会降级）

	// 加载断点元数据（仅随机模式 + 已知大小；顺序 sink 无断点概念）。
	var pf *progressFile
	if !sequential && total > 0 {
		if data, ok := sink.LoadMeta(); ok {
			var loaded progressFile
			if json.Unmarshal(data, &loaded) == nil && loaded.URL == t.opts.URL && loaded.Total == total {
				pf = &loaded
			}
		}
	}

	// 规划分片：顺序 sink 强制单片（整段流式）；随机 sink 保持多线程分片。
	threads := t.opts.Threads
	if sequential {
		threads = 1
	}
	chunks := planChunks(total, threads, t.opts.ChunkSize)
	if pf != nil && len(pf.Chunks) == len(chunks) {
		for i := range chunks {
			chunks[i].Done = pf.Chunks[i].Done
			if chunks[i].Done > chunks[i].End-chunks[i].Start+1 {
				chunks[i].Done = chunks[i].End - chunks[i].Start + 1
			}
		}
	}
	t.mu.Lock()
	t.chunks = chunks
	var sum int64
	for _, c := range chunks {
		sum += c.Done
	}
	t.loaded = sum
	t.mu.Unlock()

	// 保存初始元数据（顺序 sink 内部可 no-op）。
	t.saveProgress()
	return nil
}

// downloadChunk 下载单个分片（支持暂停检测）。
func (t *Task) downloadChunk(ctx context.Context, idx int) error {
	t.mu.RLock()
	c := t.chunks[idx]
	total := t.total
	client := t.client()
	sequential := t.sequential
	sink := t.sink
	t.mu.RUnlock()

	chunkLen := c.End - c.Start + 1
	// 已完成（断点续传）。
	if c.Done >= chunkLen && !sequential {
		return nil
	}
	// 顺序 sink（StreamSaver）或未知大小：整段 GET + 顺序写，不使用 Range 分片。
	if sequential || total <= 0 {
		return t.downloadChunkStream(ctx, idx, client)
	}

	start := c.Start + c.Done
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, t.opts.URL, nil)
	t.applyHeader(req)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, c.End))
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("gx/download: 分片 %d 请求失败: %w", idx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		// 服务端不支持 Range：降级——重新从 0 全量下载到临时 buffer，再写回。
		if resp.StatusCode == http.StatusOK {
			return t.downloadChunkFallback(ctx, idx, resp.Body)
		}
		return fmt.Errorf("gx/download: 分片 %d 状态 %d", idx, resp.StatusCode)
	}

	buf := make([]byte, 64<<10)
	pos := start
	for {
		// 暂停检测：忙等小睡，不烧 CPU。
		for t.paused.Load() && ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := sink.WriteAt(buf[:n], pos); werr != nil {
				return werr
			}
			pos += int64(n)
			added := int64(n)
			t.mu.Lock()
			t.chunks[idx].Done += added
			t.loaded += added
			t.mu.Unlock()
			t.tickSpeed(added)
		}
		if rerr != nil {
			if rerr == io.EOF {
				return nil
			}
			return fmt.Errorf("gx/download: 读分片 %d 失败: %w", idx, rerr)
		}
	}
}

// downloadChunkFallback 服务端忽略 Range 时的降级：读取全量响应体，只取本分片区间。
func (t *Task) downloadChunkFallback(ctx context.Context, idx int, body io.Reader) error {
	t.mu.RLock()
	c := t.chunks[idx]
	sink := t.sink
	t.mu.RUnlock()
	if c.Done > 0 {
		// 已部分下载但服务端不支持 Range：从头重下本分片。
		t.mu.Lock()
		t.loaded -= c.Done
		t.chunks[idx].Done = 0
		t.mu.Unlock()
	}
	// 服务端忽略 Range 时返回的是从文件 0 开始的完整响应流。pos 是响应体位置，
	// 也就是目标文件的绝对偏移。每个分片只负责 [c.Start, c.End]（End 含端点）：
	//   - pos < c.Start：属于其他分片，跳过；
	//   - c.Start <= pos <= c.End：只写落在区间内的部分到其绝对偏移；
	//   - pos > c.End：本分片已取完，结束。
	// 绝不能从偏移 0 开始写——那会覆盖其他分片区域、并让 Done/loaded 统计错乱。
	buf := make([]byte, 64<<10)
	var pos int64
	for {
		// 暂停检测：与正常 Range 路径一致（downloadChunk / downloadChunkStream），
		// 忙等小睡不烧 CPU；暂停期间不读 body，进度不再增长。
		for t.paused.Load() && ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, rerr := body.Read(buf)
		if n > 0 {
			if pos > c.End {
				return nil
			}
			// 本次读取与 [c.Start, c.End] 的交集 [lo, hi]。
			lo, hi := pos, pos+int64(n)-1
			if lo < c.Start {
				lo = c.Start
			}
			if hi > c.End {
				hi = c.End
			}
			if lo <= hi {
				off := lo - pos
				take := hi - lo + 1
				if _, werr := sink.WriteAt(buf[off:off+take], lo); werr != nil {
					return werr
				}
				t.mu.Lock()
				t.chunks[idx].Done = hi - c.Start + 1 // 单调递增的本分片完成量
				t.loaded += take
				t.mu.Unlock()
				t.tickSpeed(take)
			}
			pos += int64(n)
		}
		if rerr != nil {
			if rerr == io.EOF {
				return nil
			}
			return rerr
		}
	}
}

// downloadChunkStream 顺序流式下载：整段 GET，按到达顺序写入 sink。
// 未知大小的本地下载与所有顺序 sink（StreamSaver）都走这里。
func (t *Task) downloadChunkStream(ctx context.Context, idx int, client *http.Client) error {
	t.mu.RLock()
	sink := t.sink
	sequential := t.sequential
	t.mu.RUnlock()

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, t.opts.URL, nil)
	t.applyHeader(req)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("gx/download: 流式下载状态 %d", resp.StatusCode)
	}
	buf := make([]byte, 64<<10)
	for {
		// 暂停检测。
		for t.paused.Load() && ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := sink.Write(buf[:n]); werr != nil {
				return werr
			}
			t.mu.Lock()
			t.loaded += int64(n)
			t.chunks[idx].Done += int64(n)
			// 顺序 sink 的大小已在 prepare 探测；未知大小则边下边累加。
			if !sequential {
				t.total += int64(n)
			}
			t.mu.Unlock()
			t.tickSpeed(int64(n))
		}
		if rerr != nil {
			if rerr == io.EOF {
				return nil
			}
			return rerr
		}
	}
}

// commit 提交落盘：随机 sink 原子重命名 .part→目标；顺序 sink 关闭流触发下载。
func (t *Task) commit() error {
	t.mu.RLock()
	sink := t.sink
	t.mu.RUnlock()
	return sink.Commit()
}

// saveProgress 保存断点元数据（尽力而为；顺序 sink 内部 no-op）。
func (t *Task) saveProgress() {
	t.mu.RLock()
	sink := t.sink
	pf := progressFile{
		URL: t.opts.URL, Total: t.total,
		Chunks: append([]chunk(nil), t.chunks...),
	}
	t.mu.RUnlock()
	if sink == nil {
		return
	}
	data, err := json.Marshal(pf)
	if err != nil {
		return
	}
	_ = sink.SaveMeta(data)
}

// abort 放弃落盘（取消/错误时调用；顺序 sink 取消流，随机 sink 保留 .part 供续传）。
func (t *Task) abort() {
	t.mu.RLock()
	sink := t.sink
	t.mu.RUnlock()
	if sink != nil {
		_ = sink.Abort()
	}
}

// reportProgress 计算并上报进度（含瞬时速度与剩余时间）。
func (t *Task) reportProgress() {
	t.mu.RLock()
	loaded, total := t.loaded, t.total
	threads := t.opts.Threads
	t.mu.RUnlock()
	t.speedMu.Lock()
	speed := t.instSpeed
	t.speedMu.Unlock()
	// 快速下载（<0.5s）瞬时窗口尚未形成时用平均速度兜底，避免显示 0 B/s。
	if speed <= 0 {
		t.mu.RLock()
		start := t.startedAt
		t.mu.RUnlock()
		if !start.IsZero() {
			if secs := time.Since(start).Seconds(); secs > 0 && loaded > 0 {
				speed = float64(loaded) / secs
			}
		}
	}
	pct := float64(0)
	remain := float64(0)
	if total > 0 {
		pct = float64(loaded) / float64(total) * 100
		if speed > 0 {
			remain = float64(total-loaded) / speed
		}
	}
	t.opts.OnProgress(Progress{
		Loaded: loaded, Total: total, Speed: speed,
		Percent: pct, Threads: threads, Remaining: remain,
	})
}

// tickSpeed 更新瞬时速度（滑动 500ms 窗口）。
func (t *Task) tickSpeed(added int64) {
	t.speedMu.Lock()
	defer t.speedMu.Unlock()
	now := time.Now()
	if t.lastSample.IsZero() {
		t.lastSample = now
		t.lastLoaded += added
		return
	}
	elapsed := now.Sub(t.lastSample).Seconds()
	if elapsed >= 0.5 {
		t.instSpeed = float64(t.lastLoaded+added) / elapsed
		t.lastLoaded = 0
		t.lastSample = now
	} else {
		t.lastLoaded += added
	}
}

// client 返回 http.Client（带默认超时与禁用压缩）。
func (t *Task) client() *http.Client {
	if t.opts.Client != nil {
		return t.opts.Client
	}
	return &http.Client{
		Timeout: 0, // 大文件不设总超时；靠 ctx 取消
		Transport: &http.Transport{
			DisableCompression: true, // 压缩会破坏 Range 语义
		},
	}
}

// applyHeader 把自定义头写到请求。
func (t *Task) applyHeader(req *http.Request) {
	for k, v := range t.opts.Header {
		req.Header.Set(k, v)
	}
}

// probeRange 用 GET Range: bytes=0-0 探测总大小。
func probeRange(client *http.Client, ctx context.Context, rawURL string, header map[string]string) (int64, bool) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	req.Header.Set("Range", "bytes=0-0")
	resp, err := client.Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPartialContent {
		cr := resp.Header.Get("Content-Range") // bytes 0-0/TOTAL
		if i := strings.LastIndex(cr, "/"); i >= 0 && i+1 < len(cr) {
			var total int64
			if _, e := fmt.Sscanf(cr[i+1:], "%d", &total); e == nil {
				return total, true
			}
		}
	}
	return 0, false
}

// planChunks 规划分片。total<=0 时只产生 1 个未知大小分片。
func planChunks(total int64, threads int, chunkSize int64) []chunk {
	if total <= 0 {
		return []chunk{{Index: 0, Start: 0, End: 0, Done: 0}}
	}
	// 目标分片数：线程数（每线程一片），但单片不超过 chunkSize。
	n := threads
	if n <= 0 {
		n = 4
	}
	// 若 chunkSize 偏小导致分片数超过线程数太多，按 chunkSize 分片（更细的续传粒度）。
	bySize := (total + chunkSize - 1) / chunkSize
	if bySize > int64(n) {
		// 限制分片数量避免元数据过大：最多 threads*4 片。
		maxChunks := int64(n * 4)
		if bySize > maxChunks {
			bySize = maxChunks
		}
		n = int(bySize)
	}
	if int64(n) > total {
		n = int(total)
	}
	size := total / int64(n)
	rem := total % int64(n)
	chunks := make([]chunk, 0, n)
	var start int64
	for i := 0; i < n; i++ {
		len_ := size
		if i < int(rem) {
			len_++
		}
		end := start + len_ - 1
		chunks = append(chunks, chunk{Index: i, Start: start, End: end})
		start = end + 1
	}
	return chunks
}

// inferFileName 从 URL 推断文件名。
func inferFileName(rawURL string) string {
	u, err := url.Parse(rawURL)
	name := "download"
	if err == nil {
		base := filepath.Base(u.Path)
		if base != "" && base != "." && base != "/" {
			name = base
		}
	}
	if name == "" || name == "download" {
		return fmt.Sprintf("download-%d", time.Now().UnixNano())
	}
	return name
}

// SortChunks 按索引排序分片（测试/调试用）。
func SortChunks(cs []chunk) []chunk {
	out := append([]chunk(nil), cs...)
	sort.Slice(out, func(i, j int) bool { return out[i].Index < out[j].Index })
	return out
}

// 编译期断言：错误类型可用 errors.Is。
var _ = errors.Is

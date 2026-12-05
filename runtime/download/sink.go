package download

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// SinkMode 描述落盘后端的写入能力，决定 Task 的调度策略。
type SinkMode int

const (
	// SinkRandom 支持随机写（WriteAt）：多线程 Range 分片 + 断点续传 +
	// 提交期原子重命名。默认文件落盘与本模式对应。
	SinkRandom SinkMode = iota
	// SinkSequential 仅支持顺序写（Write）：单连接流式输出，提交即关闭。
	// 浏览器 StreamSaver（把字节流直接喂进下载器）属此模式——无法随机写、
	// 无法重命名临时文件，故不支持断点续传与多线程分片。
	SinkSequential
)

// ErrNoRandomWrite 是顺序 sink 收到随机写请求时的哨兵错误。
// Task 绝不会在 SinkSequential 下调用 WriteAt；该错误用于防御性断言。
var ErrNoRandomWrite = errors.New("gx/download: sink 不支持随机写")

// Sink 是「写到本地」的落盘协议，由各后端可选实现。
//
// 契约刻意压到最小：只关心「目标字节 + 生命周期」，不碰 HTTP/分片调度。
// 这样桌面端（Skia/Rust/headless）用默认的 fileSink 保持既有行为，Web 端
// 用 StreamSaver sink 把字节流直接写进浏览器下载器，而 Task 一套代码通吃。
//
// 生命周期：Prepare → (WriteAt | Write)* → Commit | Abort。
// 每创建一个 Task 必须配一个全新 Sink（sink 持有单次下载的状态）。
type Sink interface {
	// Mode 返回写入模式，Task 据此选择多线程分片或顺序流。
	Mode() SinkMode
	// Name 返回目标名（日志/事件用）。
	Name() string
	// Prepare 准备目标。total>0 表示已知大小；<=0 表示流式（未知大小）。
	Prepare(dest string, total int64) error
	// WriteAt 在 off 偏移写入 p。仅 SinkRandom 会被调用。
	WriteAt(p []byte, off int64) (int, error)
	// Write 顺序追加写入 p。SinkRandom/SinkSequential 都可能调用。
	Write(p []byte) (int, error)
	// LoadMeta 读取断点元数据；ok=false 表示无断点（或后端不支持）。
	LoadMeta() (data []byte, ok bool)
	// SaveMeta 保存断点元数据；顺序 sink 可实现为空操作。
	SaveMeta(data []byte) error
	// Commit 提交落盘：随机模式原子重命名 .part→目标；顺序模式关闭流。
	Commit() error
	// Abort 放弃：顺序模式取消流；随机模式保留 .part 以支持断点续传。
	Abort() error
}

// ResumeMeta 是 Task 与 Sink 之间传递的断点元数据格式（JSON）。
// 定义在此处让 sink 实现无需 import download 包内部类型即可透明转发原始字节。
type ResumeMeta = progressFile

// ---- 默认实现：本地文件落盘（随机写 + 断点续传 + 原子重命名）----

// fileSink 是默认落盘实现，行为与引入协议前 Task 内的 os.* 逻辑完全一致。
type fileSink struct {
	mu       sync.Mutex
	dest     string // 目标绝对路径
	part     string // 临时文件路径（dest + ".part"）
	f        *os.File
	seqOff   int64 // 顺序写游标（仅 Write 使用）
	prepared bool
}

// NewFileSink 返回默认文件落盘 sink。
func NewFileSink() Sink { return &fileSink{} }

func (s *fileSink) Mode() SinkMode { return SinkRandom }

func (s *fileSink) Name() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dest
}

func (s *fileSink) Prepare(dest string, total int64) error {
	abs, err := filepath.Abs(dest)
	if err != nil {
		abs = dest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dest = abs
	s.part = abs + ".part"
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return fmt.Errorf("gx/download: 建目录失败: %w", err)
	}
	// O_RDWR：既支持 WriteAt 随机写，也支持顺序写；不截断已有内容以便续传。
	flags := os.O_CREATE | os.O_RDWR
	if total <= 0 {
		// 未知大小：流式追加，从头开始。
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(s.part, flags, 0o644)
	if err != nil {
		return fmt.Errorf("gx/download: 打开 .part 失败: %w", err)
	}
	if total > 0 {
		// 预分配：Truncate 到目标大小，保留已下载区间（续传时由调用方跳过）。
		if err := f.Truncate(total); err != nil {
			_ = f.Close()
			return fmt.Errorf("gx/download: 预分配 .part 失败: %w", err)
		}
	}
	s.f = f
	s.seqOff = 0
	s.prepared = true
	return nil
}

func (s *fileSink) WriteAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.prepared || s.f == nil {
		return 0, errors.New("gx/download: sink 未 Prepare")
	}
	n, err := s.f.WriteAt(p, off)
	if err != nil {
		return n, fmt.Errorf("gx/download: 写 .part 失败: %w", err)
	}
	return n, nil
}

func (s *fileSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.prepared || s.f == nil {
		return 0, errors.New("gx/download: sink 未 Prepare")
	}
	n, err := s.f.WriteAt(p, s.seqOff)
	if err != nil {
		return n, fmt.Errorf("gx/download: 写 .part 失败: %w", err)
	}
	s.seqOff += int64(n)
	return n, nil
}

func (s *fileSink) LoadMeta() ([]byte, bool) {
	s.mu.Lock()
	part := s.part
	s.mu.Unlock()
	if part == "" {
		return nil, false
	}
	data, err := os.ReadFile(part + ".json")
	if err != nil {
		return nil, false
	}
	return data, true
}

func (s *fileSink) SaveMeta(data []byte) error {
	s.mu.Lock()
	part := s.part
	s.mu.Unlock()
	if part == "" {
		return errors.New("gx/download: sink 未 Prepare")
	}
	if err := os.WriteFile(part+".json", data, 0o644); err != nil {
		return fmt.Errorf("gx/download: 写断点元数据失败: %w", err)
	}
	return nil
}

func (s *fileSink) Commit() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f != nil {
		_ = s.f.Sync()
		_ = s.f.Close()
		s.f = nil
	}
	if err := os.Rename(s.part, s.dest); err != nil {
		return fmt.Errorf("gx/download: 合并文件失败: %w", err)
	}
	_ = os.Remove(s.part + ".json")
	s.prepared = false
	return nil
}

func (s *fileSink) Abort() error {
	// 随机模式保留 .part 与元数据以支持断点续传——与协议引入前 Cancel 的行为一致。
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f != nil {
		_ = s.f.Close()
		s.f = nil
	}
	s.prepared = false
	return nil
}

package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robertpanvip/gox-core/internal/buildcheck"
	"github.com/robertpanvip/gox-core/internal/typecheck"
	"github.com/robertpanvip/gox-core/pkg/gxcore"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// Server 是 GX 语言服务器。
type Server struct {
	in      io.Reader
	out     io.Writer
	docs    map[string]*document // uri -> 文档状态
	checker *buildcheck.Checker
	// timp 类型感知补全会话（点号上下文惰性创建，std 依赖图只建一次）
	// 统一由 (*Server).typeImporter() 创建，timpOnce 保证并发安全；
	// 历史三处（completion/navigation/signature）重复初始化已收敛到此。
	timp     *typecheck.Importer
	timpOnce sync.Once

	// writeMu 串行化所有 JSON-RPC 写入：主循环写响应，诊断 worker 写通知。
	writeMu sync.Mutex

	// 诊断延迟优化：didChange 先同步发布廉价的 GX 语义诊断，
	// 昂贵的 go build 兜底交给后台 worker，合并连击并可取消过期检查。
	diagMu        sync.Mutex
	diagWake      chan struct{}
	diagStop      chan struct{}
	diagStopOne   sync.Once
	diagJobs      map[string]diagJob
	diagSeq       uint64
	diagCancel    map[string]context.CancelFunc
	diagCancelSeq map[string]uint64
	diagStarted   bool

	// docsMu 保护 docs map 的并发访问：主循环读写，诊断 worker 的
	// 项目级检查快照只读。
	docsMu sync.Mutex

	// 跨文件 gxcore.Workspace 惰性缓存（refs/rename 用）：文档集合或内容
	// 变化时 wsStamp++，缓存失效。仅主循环访问，无需额外锁。
	wsCache  *gxcore.Workspace
	wsStamp  uint64
	wsCached uint64
	// wsDocSrcs 是 wsCache 构建时的文档身份快照：uri → {源码, ImportPath}。
	// gxWorkspace 失效时用它判断"文档身份是否变化"：仅源码变化走
	// Workspace.UpdateDocument 增量；URI 集合变化、ImportPath 变化（评审 P1：
	// 模块路径变更会改变 Package identity，源码却可能不变）都回退全量重建。
	// 仅主循环访问，与 wsCache 同生命周期。
	wsDocSrcs map[string]wsDocSnapshot

	// 项目级检查的 checker 配置记录（仅诊断 worker 访问）：与上次相同时
	// 跳过重配，避免每轮清空 checker 缓存。
	projCfgMu    sync.Mutex
	projModule   string
	projReplaces map[string]string
}

type diagJob struct {
	uri  string
	text string
	seq  uint64
}

type document struct {
	Text         string
	Symbols      *SymbolMap
	SymbolsDirty bool
	// GX 是 gxcore 统一核心的位置查询门面（P3），与 Symbols 同批失效。
	GX *gxcore.Query
}

// typeImporter 是持久类型检查会话的**唯一创建入口**（阶段 2）。
// 桌面端数据源为本机 GOROOT 磁盘视图；timpOnce 保证并发安全且只建一次。
func (s *Server) typeImporter() *typecheck.Importer {
	s.timpOnce.Do(func() {
		gr := runtime.GOROOT()
		if gr == "" {
			return
		}
		s.timp = typecheck.NewImporter(typecheck.DiskLookup(filepath.Join(gr, "src"), runtime.GOOS, runtime.GOARCH))
	})
	return s.timp
}

// NewServer 创建 server；checker 可为 nil（将内部创建默认检查器）。
func NewServer(in io.Reader, out io.Writer, checker *buildcheck.Checker) *Server {
	if checker == nil {
		checker = buildcheck.New(64)
		// 生成的 Go 代码声明 go 1.27；固定 toolchain 避免默认 go 联网下载卡住。
		checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	}
	return &Server{
		in:            in,
		out:           out,
		docs:          map[string]*document{},
		checker:       checker,
		diagWake:      make(chan struct{}, 1),
		diagStop:      make(chan struct{}),
		diagJobs:      map[string]diagJob{},
		diagCancel:    map[string]context.CancelFunc{},
		diagCancelSeq: map[string]uint64{},
	}
}

// Checker 返回内部检查器（供注入 toolchain）。
func (s *Server) Checker() *buildcheck.Checker { return s.checker }

// Run 启动主循环，直到 stdin 关闭或收到 exit。
func (s *Server) Run() error {
	r := bufio.NewReader(s.in)
	w := bufio.NewWriter(s.out)
	defer w.Flush()

	// 后台诊断 worker 只在真正的主循环里启动；直接调用 handleNotification 的单测
	// 仍走同步快路径，不需要 goroutine。
	s.diagMu.Lock()
	s.diagStarted = true
	s.diagMu.Unlock()
	go s.diagnosticsLoop(w)
	defer s.stopDiagnostics()

	for {
		req, body, err := readMessage(r)
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if req == nil { // 通知解析失败，跳过
			continue
		}
		if req.Method == "exit" {
			return nil
		}

		if req.ID == nil { // 通知
			// panic 隔离：通知处理（含同步快路径诊断）panic 不能杀死主循环，
			// 否则服务器进程退出，编辑器侧表现为 LSP 静默断连、诊断滞留旧值。
			func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("notification %s panic recovered: %v", req.Method, r)
					}
				}()
				s.handleNotification(req, body, w)
			}()
			// 通知（如 textDocument/didOpen 触发的 publishDiagnostics）产生的输出必须立即
			// 推送给客户端，否则诊断会滞留在缓冲区，直到下一个带 id 的请求才可见。
			// 编辑器依赖诊断即时到达来刷新波浪线，这里不能等。
			w.Flush()
			continue
		}

		result, rpcErr := func() (result any, rpcErr *RPCError) {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("request %s panic recovered: %v", req.Method, r)
					rpcErr = &RPCError{Code: -32603, Message: fmt.Sprintf("internal panic: %v", r)}
				}
			}()
			return s.handleRequest(req, body)
		}()
		resp := ResponseMessage{JSONRPC: "2.0", ID: req.ID}
		if rpcErr != nil {
			resp.Error = rpcErr
		} else {
			resp.Result = result
		}
		if result == nil && rpcErr == nil {
			// JSON-RPC 2.0：成功响应必须携带 result（null 合法）。
			// omitempty 会把 nil any 整个丢掉，产出缺 result 字段的坏帧
			// （IDE 端按错误处理，导航/补全静默失效）。
			resp.Result = json.RawMessage("null")
		}
		if err := s.writeMessage(w, resp); err != nil {
			return err
		}
		w.Flush()
	}
}

func (s *Server) handleRequest(req *RequestMessage, body []byte) (any, *RPCError) {
	// UTF-16（LSP 默认）→ 字节列（编译器内部）：在 handler 解析 body 前统一换算。
	// 取不到文档（如 initialize/shutdown）时不改，保持原样。
	linesForURI := func(uri string) []string {
		if d, ok := s.docForURI(uri); ok {
			return strings.Split(d.Text, "\n")
		}
		return nil
	}
	body = convertBodyPositionsToBytes(body, linesForURI)

	// 请求里的 uri（响应转换 defaultLines 用）：优先 textDocument.uri，其次 params.uri。
	var reqURI string
	var env reqPositionEnvelope
	if json.Unmarshal(body, &env) == nil {
		reqURI = env.TextDocument.URI
	}
	defaultLines := linesForURI(reqURI)

	result, rpcErr := s.dispatch(req, body)
	if rpcErr != nil || result == nil {
		return result, rpcErr
	}
	// 字节列 → UTF-16：所有响应里的 character 字段统一换算（Location/Diagnostic/Edit 等）。
	return convertValueCharsToUtf16(result, defaultLines, linesForURI), nil
}

// dispatch 是原 handleRequest 的 switch 主体，位置转换已在 handleRequest 完成。
func (s *Server) dispatch(req *RequestMessage, body []byte) (any, *RPCError) {
	switch req.Method {
	case "initialize":
		return InitializeResult{
			Capabilities: ServerCapabilities{
				TextDocumentSync:           1, // full
				DefinitionProvider:         true,
				HoverProvider:              true,
				CompletionProvider:         &CompletionOptions{TriggerCharacters: []string{"."}, ResolveProvider: true},
				SignatureHelpProvider:      &SignatureHelpOptions{TriggerCharacters: []string{"(", ","}},
				DocumentSymbolProvider:     true,
				TypeDefinitionProvider:     true,
				ImplementationProvider:     true,
				RenameProvider:             true,
				DocumentFormattingProvider: true,
				ReferencesProvider:         true,
				DocumentHighlightProvider:  true,
				CodeActionProvider:         &CodeActionOptions{CodeActionKinds: []string{"quickfix", "source.organizeImports"}},
				DiagnosticProvider:         &DiagnosticOptions{},
				WorkspaceSymbolProvider:    true,
				SemanticTokensProvider: &SemanticTokensOptions{
					Legend: SemanticTokensLegend{TokenTypes: typecheck.Legend(), TokenModifiers: []string{}},
					Full:   true,
				},
				Workspace: &WorkspaceOptions{FileOperations: &FileOperationOptions{
					WillRenameFiles: &FileOperationRegistrationOptions{Filters: []FileOperationFilter{{Pattern: FileOperationPattern{Glob: "**/*.gx"}}}},
					DidRenameFiles:  &FileOperationRegistrationOptions{Filters: []FileOperationFilter{{Pattern: FileOperationPattern{Glob: "**/*.gx"}}}},
				}},
			},
			ServerInfo: ServerInfo{Name: "gox-lsp", Version: "0.1.0"},
		}, nil
	case "shutdown":
		return nil, nil
	case "textDocument/definition":
		return s.definition(body)
	case "textDocument/hover":
		return s.hover(body)
	case "textDocument/typeDefinition":
		return s.typeDefinition(body)
	case "textDocument/implementation":
		return s.implementation(body)
	case "textDocument/references":
		return s.references(body)
	case "textDocument/documentHighlight":
		return s.documentHighlight(body)
	case "textDocument/codeAction":
		return s.codeAction(body)
	case "textDocument/semanticTokens/full":
		return s.semanticTokens(body)
	case "textDocument/inlayHints":
		return s.inlayHints(body)
	case "completionItem/resolve":
		return s.completionResolve(body)
	case "textDocument/diagnostic":
		return s.pullDiagnostic(body)
	case "workspace/willRenameFiles":
		return s.willRenameFiles(body)
	case "workspace/symbol":
		return s.workspaceSymbol(body)
	case "textDocument/signatureHelp":
		return s.signatureHelp(body)
	case "textDocument/completion":
		return s.completion(body)
	case "textDocument/documentSymbol":
		return s.documentSymbol(body)
	case "textDocument/rename":
		return s.rename(body)
	case "textDocument/formatting":
		return s.formatting(body)
	default:
		return nil, &RPCError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)}
	}
}

func (s *Server) handleNotification(req *RequestMessage, body []byte, w *bufio.Writer) {
	switch req.Method {
	case "initialized":
		// no-op
	case "textDocument/didOpen":
		var p DidOpenParams
		if json.Unmarshal(body, &p) == nil {
			uri := p.TextDocument.URI
			s.docsMu.Lock()
			s.docs[uri] = &document{Text: p.TextDocument.Text, SymbolsDirty: true}
			s.docsMu.Unlock()
			s.wsStamp++
			// 立刻给出 GX 语义/词法诊断；go build 兜底异步补发。
			s.publishFastDiagnostics(uri, w)
			s.scheduleDeepDiagnostics(uri, p.TextDocument.Text)
		}
	case "textDocument/didChange":
		var p DidChangeParams
		if json.Unmarshal(body, &p) == nil {
			if d := s.docs[p.TextDocument.URI]; d != nil && len(p.ContentChanges) > 0 {
				newText := p.ContentChanges[len(p.ContentChanges)-1].Text
				// 无变化去重（性能调研阶段 1）：同文本重发语义幂等，直接短路，
				// 避免 wsStamp++ 让下一次跨文件查询触发整个 Workspace 全量重建，
				// 也避免重复发布诊断/重启 deep 检查。
				if newText == d.Text {
					break
				}
				d.Text = newText
				d.SymbolsDirty = true
				s.wsStamp++
				s.publishFastDiagnostics(p.TextDocument.URI, w)
				s.scheduleDeepDiagnostics(p.TextDocument.URI, d.Text)
			}
		}
	case "textDocument/didSave":
		// 保存后 buffer 与磁盘一致：项目级检查可以用磁盘内容覆盖该文件，
		// 触发一次 deep 检查把全项目诊断补齐。
		var p DidSaveParams
		if json.Unmarshal(body, &p) == nil {
			if d := s.docs[p.TextDocument.URI]; d != nil {
				s.scheduleDeepDiagnostics(p.TextDocument.URI, d.Text)
			}
		}
	case "workspace/didRenameFiles":
		s.didRenameFiles(body, w)
	case "textDocument/didClose":
		var p DidCloseParams
		if json.Unmarshal(body, &p) == nil {
			s.docsMu.Lock()
			delete(s.docs, p.TextDocument.URI)
			s.docsMu.Unlock()
			s.wsStamp++
			s.cancelDeepDiagnostics(p.TextDocument.URI)
			// 清空诊断
			if err := s.writeMessage(w, NotificationMessage{
				JSONRPC: "2.0", Method: "textDocument/publishDiagnostics",
				Params: mustJSON(PublishDiagnosticsParams{URI: p.TextDocument.URI, Diagnostics: []Diagnostic{}}),
			}); err != nil {
				_ = err
			}
		}
	}
}

func (s *Server) publishDiagnostics(uri string, w *bufio.Writer) {
	d := s.docs[uri]
	if d == nil {
		return
	}
	diags, _, err := compileAndCheck(d.Text, s.checker)
	s.publishDiagnosticsSnapshot(uri, d.Text, diags, err, w)
}

// publishFastDiagnostics 只跑 syntax.Compile + GX 语义层检查，不启动 go build。
// 这部分在编辑器每次 didChange 时同步执行，保证波浪线不被几秒的构建拖住。
func (s *Server) publishFastDiagnostics(uri string, w *bufio.Writer) {
	d := s.docs[uri]
	if d == nil {
		return
	}
	diags, _, err := compileAndCheckFast(d.Text)
	s.publishDiagnosticsSnapshot(uri, d.Text, diags, err, w)
}

// publishDiagnosticsSnapshot 用传入的源码快照做字节列→UTF-16 转换。
// 后台检查用的是快照，不能读当前文档（用户可能已经又敲了几个字）。
func (s *Server) publishDiagnosticsSnapshot(uri, text string, diags []Diagnostic, err error, w *bufio.Writer) {
	if err != nil && len(diags) == 0 {
		diags = []Diagnostic{{
			Range: Range{Start: Position{}, End: Position{}}, Severity: 1, Source: "gox", Message: err.Error(),
		}}
	}
	if len(diags) > 0 {
		lines := strings.Split(text, "\n")
		for i := range diags {
			diags[i].Range.Start.Character = syntaxapi.ByteColToUtf16Col(lineAt(lines, diags[i].Range.Start.Line), diags[i].Range.Start.Character)
			diags[i].Range.End.Character = syntaxapi.ByteColToUtf16Col(lineAt(lines, diags[i].Range.End.Line), diags[i].Range.End.Character)
		}
	}
	_ = s.writeMessage(w, NotificationMessage{
		JSONRPC: "2.0", Method: "textDocument/publishDiagnostics",
		Params: mustJSON(PublishDiagnosticsParams{URI: uri, Diagnostics: diags}),
	})
}

// writeMessage 串行化 JSON-RPC 写入并立即 flush：主循环和诊断 worker 共用同一个 writer。
// panic 安全：writeMu 持锁期间的 panic 必须 defer 解锁，否则整个服务端的所有
// 后续写入（诊断 publish 和请求响应）永久阻塞，表现为「诊断冻结在旧状态」。
func (s *Server) writeMessage(w *bufio.Writer, v any) (err error) {
	if w == nil {
		return nil
	}
	s.writeMu.Lock()
	defer func() {
		if r := recover(); r != nil {
			log.Printf("writeMessage panic recovered: %v", r)
			err = errWritePanicked
		}
		s.writeMu.Unlock()
	}()
	if err := writeMessage(w, v); err != nil {
		return err
	}
	return w.Flush()
}

// errWritePanicked 写路径 panic 恢复后的占位错误（调用方只做丢弃处理）。
var errWritePanicked = errors.New("writeMessage panicked")

// scheduleDeepDiagnostics 记录最新文本并唤醒 worker；连续敲键只保留最后一份。
func (s *Server) scheduleDeepDiagnostics(uri, text string) {
	s.diagMu.Lock()
	s.diagSeq++
	seq := s.diagSeq
	if cancel := s.diagCancel[uri]; cancel != nil {
		cancel() // 上一次 go build 已经过期，别让它回头覆盖新结果
		delete(s.diagCancel, uri)
		delete(s.diagCancelSeq, uri)
	}
	s.diagJobs[uri] = diagJob{uri: uri, text: text, seq: seq}
	started := s.diagStarted
	s.diagMu.Unlock()
	if started {
		select {
		case s.diagWake <- struct{}{}:
		default:
		}
	}
}

func (s *Server) cancelDeepDiagnostics(uri string) {
	s.diagMu.Lock()
	defer s.diagMu.Unlock()
	if cancel := s.diagCancel[uri]; cancel != nil {
		cancel()
		delete(s.diagCancel, uri)
		delete(s.diagCancelSeq, uri)
	}
	delete(s.diagJobs, uri)
}

func (s *Server) stopDiagnostics() {
	s.diagStopOne.Do(func() {
		close(s.diagStop)
		s.diagMu.Lock()
		for uri, cancel := range s.diagCancel {
			cancel()
			delete(s.diagCancel, uri)
			delete(s.diagCancelSeq, uri)
		}
		s.diagJobs = map[string]diagJob{}
		s.diagMu.Unlock()
	})
}

const diagnosticDebounce = 120 * time.Millisecond

// diagnosticsLoop 合并连击后跑昂贵的 go build 检查，并把结果作为第二次
// publishDiagnostics 发回。发布前校验 seq，过期结果直接丢弃。
func (s *Server) diagnosticsLoop(w *bufio.Writer) {
	for {
		select {
		case <-s.diagStop:
			return
		case <-s.diagWake:
			// 连击期间 wake 已缓冲，等一小会儿让最新文本落到 diagJobs。
			timer := time.NewTimer(diagnosticDebounce)
			select {
			case <-s.diagStop:
				timer.Stop()
				return
			case <-timer.C:
			}
			s.diagMu.Lock()
			jobs := make([]diagJob, 0, len(s.diagJobs))
			for uri, job := range s.diagJobs {
				jobs = append(jobs, job)
				delete(s.diagJobs, uri)
			}
			s.diagMu.Unlock()

			for _, job := range jobs {
				// panic 隔离：单次检查 panic 只丢弃本轮，绝不能杀死 worker
				// goroutine——worker 一死，所有后续 deep 诊断永远不发布，
				// 编辑器诊断就冻结在最后一次快路径的状态（实测故障模式）。
				func() {
					defer func() {
						if r := recover(); r != nil {
							log.Printf("diagnostics job %s panic recovered: %v", job.uri, r)
						}
					}()
					s.runDiagJob(job, w)
				}()
			}
		}
	}
}

// runDiagJob 执行单个 deep 诊断任务（项目级优先，回退单文件）。
// 从 diagnosticsLoop 抽出是为了包住 recover 边界。
func (s *Server) runDiagJob(job diagJob, w *bufio.Writer) {
	{
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		s.diagMu.Lock()
		s.diagCancel[job.uri] = cancel
		s.diagCancelSeq[job.uri] = job.seq
		s.diagMu.Unlock()

		if s.deepCheckProject(ctx, job, w) {
			// 项目级检查已按文件发布诊断。entry 的过期检查与
			// 单文件路径同样处理：有更新任务则本轮作废。
			cancel()
			s.diagMu.Lock()
			if s.diagCancelSeq[job.uri] == job.seq {
				delete(s.diagCancel, job.uri)
				delete(s.diagCancelSeq, job.uri)
			}
			stale := false
			if newer, ok := s.diagJobs[job.uri]; ok && newer.seq > job.seq {
				stale = true
			}
			s.diagMu.Unlock()
			if stale {
				return
			}
			return
		}

		diags, _, err := compileAndCheckCtx(ctx, job.text, s.checker)
		cancel()

		s.diagMu.Lock()
		if s.diagCancelSeq[job.uri] == job.seq {
			delete(s.diagCancel, job.uri)
			delete(s.diagCancelSeq, job.uri)
		}
		stale := err == context.Canceled
		if newer, ok := s.diagJobs[job.uri]; ok && newer.seq > job.seq {
			stale = true
		}
		s.diagMu.Unlock()
		if stale {
			return
		}
		s.publishDiagnosticsSnapshot(job.uri, job.text, diags, nil, w)
	}
}

func (s *Server) docForURI(uri string) (*document, bool) {
	d, ok := s.docs[uri]
	return d, ok
}

func (s *Server) symbolMap(d *document) *SymbolMap {
	if d.Symbols == nil || d.SymbolsDirty {
		d.Symbols = BuildSymbolMap(d.Text)
		d.SymbolsDirty = false
	}
	return d.Symbols
}

// gxQuery 惰性构建 gxcore 位置查询门面。符号表失效时一并重建（共享 SymbolsDirty）。
func (s *Server) gxQuery(d *document) *gxcore.Query {
	if d.GX == nil || d.SymbolsDirty {
		d.GX = gxcore.NewQuery(d.Text)
	}
	return d.GX
}

// importPathOf 从文档 URI 推断其 import 路径（module path + 相对目录）。
// 命中 go.mod 项目时返回完整路径，供 gxcore 区分同名包（a/util 与 b/util）；
// 散文件 / 无 go.mod 返回空串，gxcore 回退 package 声明名，行为不变。
func importPathOf(uri string) string {
	path, ok := uriToPath(uri)
	if !ok {
		return ""
	}
	proj := findGXProject(filepath.Dir(path))
	if proj == nil {
		return ""
	}
	rel, err := filepath.Rel(proj.root, filepath.Dir(path))
	if err != nil || strings.HasPrefix(rel, "..") {
		return ""
	}
	rel = filepath.ToSlash(rel)
	if rel == "." || rel == "" {
		return proj.modulePath
	}
	return proj.modulePath + "/" + rel
}

// gxWorkspace 惰性构建跨文件 gxcore.Workspace。任何文档集合/内容变化都会
// 递增 wsStamp 使缓存失效。查询期间 docs 不变（主循环串行），无需持锁。
//
// 【性能调研阶段 3 + 评审 P1】缓存失效时优先走增量：只有当文档"身份"完全
// 未变（URI 集合 + ImportPath），仅源码变化时，才复用现有 Workspace 并对
// 变化文档逐个 UpdateDocument——其内部已有严格前提判定（package/import/导出
// 轮廓不变才增量，否则回退全量 rebuild），语义权威仍收敛到 Project。
// URI 集合变化（新增/删除/改名）或 ImportPath 变化（模块路径变更，评审 P1：
// 源码可能不变但 Package identity 已变）只能整体 NewWorkspace。
func (s *Server) gxWorkspace() *gxcore.Workspace {
	if s.wsCache != nil && s.wsCached == s.wsStamp {
		return s.wsCache
	}
	docs := make([]gxcore.WSDoc, 0, len(s.docs))
	for uri, d := range s.docs {
		docs = append(docs, gxcore.WSDoc{URI: uri, Src: d.Text, ImportPath: importPathOf(uri)})
	}
	// map 迭代序随机：同包多文档在 Workspace 里按给定顺序拼接成联合源码，
	// 不排序则同名声明的解析结果会随进程漂移。按 URI 排序保证确定性。
	sort.Slice(docs, func(i, j int) bool { return docs[i].URI < docs[j].URI })

	// 身份不变时走批量增量（评审 P2）：收集所有源码变化的文档一次性提交，
	// Project 只 Link 一次，避免逐文档 UpdateDocument 造成 N 次全项目 Link。
	if s.wsCache != nil && sameDocSet(s.wsDocSrcs, docs) {
		changes := make([]gxcore.DocChange, 0, len(docs))
		for _, d := range docs {
			if snap := s.wsDocSrcs[d.URI]; snap.Src != d.Src {
				changes = append(changes, gxcore.DocChange{URI: d.URI, Src: d.Src})
			}
		}
		s.wsCache.UpdateDocuments(changes)
		// 即便批量增量被 Workspace 内部回退，UpdateDocuments 也会同实例全量
		// rebuild，故 wsCache 依然正确；只需刷新快照。
		s.wsDocSrcs = snapshotDocSrcs(docs)
		s.wsCached = s.wsStamp
		return s.wsCache
	}

	// 身份变化（集合 / ImportPath）或首次构建：全量重建。
	s.wsCache = gxcore.NewWorkspace(docs)
	s.wsDocSrcs = snapshotDocSrcs(docs)
	s.wsCached = s.wsStamp
	return s.wsCache
}

// wsDocSnapshot 是工作区缓存一份文档的身份快照。ImportPath 参与身份判定：
// 它决定 Package identity 与跨包分组，变化时必须全量重建（评审 P1）。
type wsDocSnapshot struct {
	Src        string
	ImportPath string
}

// sameDocSet 判断当前文档集合的 URI + ImportPath 身份是否与快照完全一致。
// 源码变化不影响此判定（走增量）；URI 集合或 ImportPath 变化则必须全量。
func sameDocSet(snapshot map[string]wsDocSnapshot, docs []gxcore.WSDoc) bool {
	if len(snapshot) != len(docs) {
		return false
	}
	for _, d := range docs {
		snap, ok := snapshot[d.URI]
		if !ok || snap.ImportPath != d.ImportPath {
			return false
		}
	}
	return true
}

// snapshotDocSrcs 生成 uri → wsDocSnapshot 身份快照。
func snapshotDocSrcs(docs []gxcore.WSDoc) map[string]wsDocSnapshot {
	m := make(map[string]wsDocSnapshot, len(docs))
	for _, d := range docs {
		m[d.URI] = wsDocSnapshot{Src: d.Src, ImportPath: d.ImportPath}
	}
	return m
}

func (s *Server) definition(body []byte) (any, *RPCError) {
	var p TextDocumentPositionParams
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, &RPCError{Code: -32602, Message: err.Error()}
	}
	d, ok := s.docForURI(p.TextDocument.URI)
	if !ok {
		return nil, nil
	}
	if loc, ok := s.typedDefinition(d.Text, p.Position.Line, p.Position.Character); ok {
		return loc, nil
	}
	// P5：本地符号走 gxcore.Workspace 精确语义（词法作用域隔离遮蔽；同包跨
	// 文件声明也能跳转），未解析（std/外部）才回退符号表的按名近似。单文档
	// 时 Workspace 退化为该文档的 Query，行为与 P3 一致。
	if def := s.gxWorkspace().Definition(p.TextDocument.URI, p.Position.Line, p.Position.Character); def != nil {
		return Location{
			URI: def.Loc.URI,
			Range: Range{
				Start: Position{Line: def.Loc.Line, Character: def.Loc.Col},
				End:   Position{Line: def.End.Line, Character: def.End.Col},
			},
		}, nil
	}
	sm := s.symbolMap(d)
	lines := strings.Split(d.Text, "\n")
	sym := sm.At(lines, p.Position.Line, p.Position.Character)
	if sym == nil {
		return nil, nil
	}
	loc := Location{
		URI: p.TextDocument.URI,
		Range: Range{
			Start: Position{Line: sym.Line, Character: sym.Col},
			End:   Position{Line: sym.Line, Character: sym.Col + len(sym.Name)},
		},
	}
	return loc, nil
}

func (s *Server) hover(body []byte) (any, *RPCError) {
	var p TextDocumentPositionParams
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, &RPCError{Code: -32602, Message: err.Error()}
	}
	d, ok := s.docForURI(p.TextDocument.URI)
	if !ok {
		return nil, nil
	}
	// P3：本地符号先走 gxcore 精确语义。命中声明后按位置取富展示文本，
	// 取不到用 gxcore 类型文本；std/外部符号回退符号表 + 类型图。
	if def := s.gxQuery(d).Definition(p.Position.Line, p.Position.Character); def != nil {
		if sym := s.symbolMap(d).DeclAt(def.Loc.Line, def.Loc.Col); sym != nil {
			value := fmt.Sprintf("**%s** — %s\n\n`%s`", sym.Name, sym.Doc, sym.Detail)
			return Hover{Contents: MarkupContent{Kind: "markdown", Value: value}}, nil
		}
		if h := s.gxQuery(d).Hover(p.Position.Line, p.Position.Character); h != nil {
			detail := h.TypeText
			if detail == "" {
				// gxcore 单文档符号表不带类型文本（方法调用尤其明显，Doc 只有
				// 「函数 DoWork」）。仅对方法调用（`recv.Method`）用 go/types 底座
				// 补真实签名（含参数/返回）；普通函数/变量保持原文，避免 typedHover
				// 对 Go 函数给出不完整文本造成回归。底座不可用则照旧用 Doc 兜底。
				lines := strings.Split(d.Text, "\n")
				if p.Position.Line >= 0 && p.Position.Line < len(lines) &&
					isSelectorCall(lines[p.Position.Line], p.Position.Character) {
					if typed, ok := s.typedHover(d.Text, p.Position.Line, p.Position.Character); ok {
						return typed, nil
					}
				}
				detail = h.Doc
			}
			value := fmt.Sprintf("**%s** — %s\n\n`%s`", h.Name, h.Doc, detail)
			return Hover{Contents: MarkupContent{Kind: "markdown", Value: value}}, nil
		}
	}
	sm := s.symbolMap(d)
	lines := strings.Split(d.Text, "\n")
	sym := sm.At(lines, p.Position.Line, p.Position.Character)
	if sym == nil {
		if hv, ok := s.typedHover(d.Text, p.Position.Line, p.Position.Character); ok {
			return hv, nil
		}
		return nil, nil
	}
	value := fmt.Sprintf("**%s** — %s\n\n`%s`", sym.Name, sym.Doc, sym.Detail)
	return Hover{Contents: MarkupContent{Kind: "markdown", Value: value}}, nil
}

func (s *Server) completion(body []byte) (any, *RPCError) {
	var p TextDocumentPositionParams
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, &RPCError{Code: -32602, Message: err.Error()}
	}
	d, ok := s.docForURI(p.TextDocument.URI)
	if !ok {
		return CompletionList{}, nil
	}
	// import 路径补全：光标在 import 字符串内（源码半截也能给清单）
	if prefix, ok := typecheck.ImportContext(d.Text, p.Position.Line, p.Position.Character); ok {
		if items := navImportItems(prefix); len(items) > 0 {
			return CompletionList{IsIncomplete: false, Items: items}, nil
		}
	}
	// P11：gxcore 统一核心优先——用户包内类型方法/struct 字段/跨包 pub 成员
	// 走精确语义图；std/未知 receiver 返回 false，继续下列回退链。
	if items, ok := s.coreCompletion(p.TextDocument.URI, p.Position.Line, p.Position.Character); ok {
		return CompletionList{IsIncomplete: false, Items: items}, nil
	}
	// 类型感知：std 包点号成员（fmt./strings.）走 typecheck + GOROOT。
	// 非点号/无类型层/映射失败时自返回 ok=false，回退符号表，零回归。
	if items, ok := s.typedCompletion(d.Text, p.Position.Line, p.Position.Character); ok {
		return CompletionList{IsIncomplete: false, Items: items}, nil
	}
	// 集合链式：runtime/list 不在 GOROOT，类型 importer 查不到；
	// 对 `xs := []T{...}` + `xs.` 按规范 §5 给出方法候选。
	if items, ok := sliceChainCompletion(d.Text, p.Position.Line, p.Position.Character); ok {
		return CompletionList{IsIncomplete: false, Items: items}, nil
	}
	sm := s.symbolMap(d)

	// T4.2：JSX 组件补全——光标处于 `<` 之后（未闭合）时，只列出组件候选
	// （大写开头的 func/type，即 GX 里 pub func/pub type 还原的导出名）。
	if inJSXTagOpen(d.Text, p.Position.Line, p.Position.Character) {
		items := make([]CompletionItem, 0)
		seen := map[string]bool{}
		for _, sym := range sm.Symbols {
			if seen[sym.Name] || !isComponentName(sym.Name) || !isComponentKind(sym.Kind) {
				continue
			}
			seen[sym.Name] = true
			items = append(items, CompletionItem{Label: sym.Name, Kind: sym.Kind, Detail: sym.Detail})
		}
		return CompletionList{IsIncomplete: false, Items: items}, nil
	}

	items := make([]CompletionItem, 0, len(sm.Symbols))
	seen := map[string]bool{}
	for _, sym := range sm.Symbols {
		if seen[sym.Name] {
			continue
		}
		seen[sym.Name] = true
		items = append(items, CompletionItem{Label: sym.Name, Kind: sym.Kind, Detail: sym.Detail})
	}
	// enum 的展开别名（ColorRed / colorGreen / ParseColor）只登记在 byName，
	// 不在 Symbols 列表里——规范 §2 承诺三种拼写都能命中同一符号，
	// 补全候选也必须露出这些生成名，否则用户敲 `Colo` 看不到任何常量。
	for name, syms := range sm.ByName() {
		if seen[name] || len(syms) == 0 {
			continue
		}
		seen[name] = true
		sym := syms[0]
		items = append(items, CompletionItem{Label: name, Kind: sym.Kind, Detail: sym.Detail})
	}
	// Go/gx 关键字与常用内置
	for _, kw := range []string{"func", "pub", "type", "enum", "var", "const", "import", "return", "map", "filter", "reduce"} {
		items = append(items, CompletionItem{Label: kw, Kind: 14, Detail: "keyword"})
	}
	return CompletionList{IsIncomplete: false, Items: items}, nil
}

func (s *Server) documentSymbol(body []byte) (any, *RPCError) {
	var p struct {
		TextDocument TextDocumentIdentifier `json:"textDocument"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, &RPCError{Code: -32602, Message: err.Error()}
	}
	d, ok := s.docForURI(p.TextDocument.URI)
	if !ok {
		return []DocumentSymbol{}, nil
	}
	sm := s.symbolMap(d)
	out := make([]DocumentSymbol, 0, len(sm.Symbols))
	for _, sym := range sm.Symbols {
		r := Range{
			Start: Position{Line: sym.Line, Character: sym.Col},
			End:   Position{Line: sym.Line, Character: sym.Col + len(sym.Name)},
		}
		out = append(out, DocumentSymbol{
			Name: sym.Name, Kind: sym.Kind, Range: r, SelectionRange: r, Detail: sym.Detail,
		})
	}
	return out, nil
}

// ---- JSON-RPC 帧读写 ----

func readMessage(r *bufio.Reader) (*RequestMessage, []byte, error) {
	var length int
	seen := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			if err == io.EOF && seen {
				break
			}
			return nil, nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if seen {
				break
			}
			continue // 跳过帧前空行
		}
		if strings.HasPrefix(strings.ToLower(line), "content-length:") {
			v := strings.TrimSpace(line[len("content-length:"):])
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return nil, nil, fmt.Errorf("invalid Content-Length %q", v)
			}
			length = n
			seen = true
		}
		// 忽略其它头（Content-Type 等）
	}
	if !seen {
		return nil, nil, nil
	}
	buf := make([]byte, length)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, nil, err
	}
	var req RequestMessage
	if err := json.Unmarshal(buf, &req); err != nil {
		return nil, buf, nil
	}
	// 各 handler 期望拿到 params 对象本身（顶层 textDocument/position 等字段），
	// 而不是包含 jsonrpc/method/params 的完整消息。
	return &req, req.Params, nil
}

func writeMessage(w *bufio.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(data)); err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// rename 实现作用域感知重命名：
// 普通符号按名字精确替换所有出现处；枚举成员按三种拼写派生替换——
// 简名 green -> 新简名、全名 ColorGreen -> Color<新简名>、跨包 colorGreen -> color<新简名>。
func (s *Server) rename(body []byte) (any, *RPCError) {
	var p RenameParams
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, &RPCError{Code: -32602, Message: err.Error()}
	}
	d, ok := s.docForURI(p.TextDocument.URI)
	if !ok {
		return nil, &RPCError{Code: -32602, Message: "document not opened"}
	}
	if we, ok := s.workspaceRename(p); ok {
		return we, nil
	}
	lines := splitLines(d.Text)
	sm := s.symbolMap(d)
	sym := sm.At(lines, p.Position.Line, p.Position.Character)
	newName := strings.TrimSpace(p.NewName)
	if newName == "" {
		return nil, &RPCError{Code: -32602, Message: "empty newName"}
	}

	// 负向守卫（对标 gopls rename/basic.txt errors.go）：_、builtin、非标识符
	// 不产生任何编辑，直接报错。必须早于 gxcore 精确路径——这些符号在 gxcore 里
	// 多为未解析引用（Definition==nil），否则会落到下方按名全局替换兜底而误改全文。
	guardWord := wordAtPos(lines, p.Position.Line, p.Position.Character)
	if guardWord == "_" {
		return nil, &RPCError{Code: -32602, Message: `can't rename "_"`}
	}
	if guardWord == "" || !isIdentStart(guardWord[0]) {
		return nil, &RPCError{Code: -32602, Message: "no identifier found"}
	}
	// builtin 名单：只有被「同名」局部声明遮蔽时才放行重命名（如 `len := 5`）。
	// 用 def.Name == guardWord 判定真正的遮蔽——不能只看 def != nil：GX AST 把
	// `var x = nil` 整段建成覆盖较宽的声明节点，光标在 nil 上会命中 x 的声明，
	// 此时 def.Name=x != nil，仍应判为内建拒绝（对标 gopls 只有解析到 universe
	// 内建对象才报 built-in，被同名变量遮蔽则可重命名）。
	if isBuiltinIdent(guardWord) {
		def := s.gxQuery(d).Definition(p.Position.Line, p.Position.Character)
		if def == nil || def.Name != guardWord {
			return nil, &RPCError{Code: -32602, Message: "built in and cannot be renamed: " + guardWord}
		}
	}

	// P4：单文档、本地符号走 gxcore 精确语义边（词法作用域，处理遮蔽/同名）。
	// 只改声明锚点 + 解析到同一 NodeID 的引用，同名但不同作用域的符号不动
	// （对标 gopls rename）。enum 成员有多拼写富逻辑，留给下方符号表路径；
	// 未解析（std/外部）符号返回 nil，同样回退。
	if sym == nil || !sym.IsEnumMember() {
		rt := s.gxQuery(d).RenameTargetAt(p.Position.Line, p.Position.Character)
		if rt != nil && rt.Name != newName {
			edits := make([]TextEdit, 0, len(rt.RefRanges)+1)
			decl := rt.DeclRange
			edits = append(edits, TextEdit{
				Range:   Range{Start: Position{Line: decl.Start.Line, Character: decl.Start.Col}, End: Position{Line: decl.End.Line, Character: decl.End.Col}},
				NewText: newName,
			})
			for _, r := range rt.RefRanges {
				edits = append(edits, TextEdit{
					Range:   Range{Start: Position{Line: r.Start.Line, Character: r.Start.Col}, End: Position{Line: r.End.Line, Character: r.End.Col}},
					NewText: newName,
				})
			}
			return WorkspaceEdit{Changes: map[string][]TextEdit{p.TextDocument.URI: edits}}, nil
		}
		if rt != nil && rt.Name == newName {
			// 新旧同名：gopls renameerr——无实际变更，返回空编辑（不报错）。
			return WorkspaceEdit{Changes: map[string][]TextEdit{p.TextDocument.URI: {}}}, nil
		}
	}

	// 符号表不含函数参数等局部标识符：光标处若能词法提取标识符，就按同名全局替换兜底。
	if sym == nil {
		word := wordAtPos(lines, p.Position.Line, p.Position.Character)
		if word == "" {
			return nil, &RPCError{Code: -32602, Message: "no symbol at position"}
		}
		if strings.ContainsAny(word, " \t\r\n") || isGoKeywordLocal(word) {
			return nil, &RPCError{Code: -32602, Message: "no symbol at position"}
		}
		edits := findIdentifierEdits(lines, map[string]string{word: newName})
		return WorkspaceEdit{Changes: map[string][]TextEdit{p.TextDocument.URI: edits}}, nil
	}

	// 构造「旧拼写 -> 新拼写」映射
	replacements := map[string]string{}
	if sym.IsEnumMember() {
		short := sym.Name // 声明处简名
		newShort := newName
		// 若用户传的是全名 ColorYellow 或跨包 colorYellow，提取成员简名 yellow
		prefix := sym.EnumType
		fullPrefix := prefix
		crossPrefix := lowerFirstLocal(prefix)
		if strings.HasPrefix(newName, fullPrefix) && len(newName) > len(fullPrefix) {
			newShort = lowerFirstLocal(newName[len(fullPrefix):])
		} else if strings.HasPrefix(newName, crossPrefix) && len(newName) > len(crossPrefix) {
			rest := newName[len(crossPrefix):]
			if rest != "" && rest[0] >= 'A' && rest[0] <= 'Z' {
				newShort = lowerFirstLocal(rest)
			}
		}
		replacements[short] = newShort
		replacements[prefix+upperFirstLocal(short)] = prefix + upperFirstLocal(newShort)
		replacements[lowerFirstLocal(prefix+upperFirstLocal(short))] = lowerFirstLocal(prefix + upperFirstLocal(newShort))
	} else {
		replacements[sym.Name] = newName
	}

	edits := findIdentifierEdits(lines, replacements)
	return WorkspaceEdit{Changes: map[string][]TextEdit{p.TextDocument.URI: edits}}, nil
}

// findIdentifierEdits 扫描所有行的标识符，按 replacements 精确替换，编辑范围按实际拼写宽度。
// formatting 处理 textDocument/formatting：返回覆盖全文的 TextEdit。
// 与 gox fmt 共用 syntax.Format，确保 CLI 与 LSP 行为一致。
func (s *Server) formatting(body []byte) (any, *RPCError) {
	var p DocumentFormattingParams
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, &RPCError{Code: -32700, Message: err.Error()}
	}
	d := s.docs[p.TextDocument.URI]
	if d == nil {
		return []TextEdit{}, nil
	}
	out := syntaxapi.Format(d.Text)
	if out == d.Text {
		return []TextEdit{}, nil
	}
	lines := strings.Split(d.Text, "\n")
	endLine := len(lines) - 1
	return []TextEdit{{
		Range: Range{
			Start: Position{Line: 0, Character: 0},
			End:   Position{Line: endLine, Character: len(lines[endLine])},
		},
		NewText: out,
	}}, nil
}

func findIdentifierEdits(lines []string, replacements map[string]string) []TextEdit {
	var edits []TextEdit
	inBlockComment := false // /* ... */ 可跨行
	for li, line := range lines {
		i := 0
		for i < len(line) {
			// 跳过注释与字符串字面量，避免把注释/文案里的同名标识符一起改掉。
			if inBlockComment {
				if i+1 < len(line) && line[i] == '*' && line[i+1] == '/' {
					inBlockComment = false
					i += 2
				} else {
					i++
				}
				continue
			}
			if i+1 < len(line) && line[i] == '/' && line[i+1] == '/' {
				break // 行尾注释，整行剩余跳过
			}
			if i+1 < len(line) && line[i] == '/' && line[i+1] == '*' {
				inBlockComment = true
				i += 2
				continue
			}
			if line[i] == '"' || line[i] == '`' || line[i] == '\'' {
				quote := line[i]
				i++
				for i < len(line) {
					if line[i] == '\\' && quote != '`' && i+1 < len(line) {
						i += 2
						continue
					}
					if line[i] == quote {
						i++
						break
					}
					i++
				}
				continue
			}
			if !isIdentByte(line[i]) {
				i++
				continue
			}
			start := i
			for i < len(line) && isIdentByte(line[i]) {
				i++
			}
			word := line[start:i]
			if repl, ok := replacements[word]; ok && repl != word {
				edits = append(edits, TextEdit{
					Range: Range{
						Start: Position{Line: li, Character: start},
						End:   Position{Line: li, Character: i},
					},
					NewText: repl,
				})
			}
		}
	}
	return edits
}

func mustJSON(v any) json.RawMessage {
	data, _ := json.Marshal(v)
	return data
}

// inJSXTagOpen 判断光标是否处于 "<" 之后、尚未输入 ">" / 空白的标签名位置，
// 用于 T4.2 的 JSX 组件补全触发判定。逐行向左扫描到行首或遇到 '>' / 空白即停。
func inJSXTagOpen(src string, line, col int) bool {
	lines := strings.Split(src, "\n")
	if line < 0 || line >= len(lines) {
		return false
	}
	s := lines[line]
	if col > len(s) {
		col = len(s)
	}
	for i := col - 1; i >= 0; i-- {
		c := s[i]
		switch {
		case c == '<':
			return true
		case c == '>' || c == ' ' || c == '\t':
			return false
		}
	}
	return false
}

// isComponentName 判断符号名是否可作 JSX 组件名（GX 导出名首字母大写）。
func isComponentName(name string) bool {
	if name == "" {
		return false
	}
	c := name[0]
	return c >= 'A' && c <= 'Z'
}

// isComponentKind 判断符号 kind 是否可能为组件（func=12 / type=5 / enum=10）。
func isComponentKind(kind int) bool {
	return kind == 12 || kind == 5 || kind == 10
}

// lineAt 取 lines 中第 line 行（0 基），越界返回空串。诊断坐标偶尔可能超出当前源码
// （如源码刚被改短但诊断未重算），此时空行会让编码转换退化为恒等，是安全的。
func lineAt(lines []string, line int) string {
	if line < 0 || line >= len(lines) {
		return ""
	}
	return lines[line]
}

// wordAtPos 提取光标处的标识符（字节列，col 指向光标之后）。供 rename 在符号表
// 查不到时兜底（如函数参数），返回空串表示光标不在标识符上。
func wordAtPos(lines []string, line, col int) string {
	if line < 0 || line >= len(lines) || col < 0 || col > len(lines[line]) {
		return ""
	}
	s := lines[line]
	start := col
	for start > 0 && isIdentByte(s[start-1]) {
		start--
	}
	end := col
	for end < len(s) && isIdentByte(s[end]) {
		end++
	}
	return s[start:end]
}

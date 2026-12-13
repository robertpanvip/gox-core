// gox-lsp 是独立的 GX 语言服务器入口（JSON-RPC over stdio）。
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/robertpanvip/gox-core/internal/buildcheck"
	"github.com/robertpanvip/gox-core/internal/lsp"
	"github.com/robertpanvip/gox-core/pkg/frontast"
)

// traceReader / traceWriter 把 stdio 原始字节流镜像到追踪文件，
// 便于排查与具体客户端（如 JetBrains 内置 LSP）之间的协议问题。
type traceReader struct {
	r io.Reader
	f *os.File
}

func (t *traceReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if n > 0 {
		fmt.Fprintf(t.f, "%s IN  %5d %q\n", time.Now().Format("15:04:05.000"), n, p[:n])
	}
	return n, err
}

type traceWriter struct {
	w io.Writer
	f *os.File
}

func (t *traceWriter) Write(p []byte) (int, error) {
	fmt.Fprintf(t.f, "%s OUT %5d %q\n", time.Now().Format("15:04:05.000"), len(p), p)
	return t.w.Write(p)
}

func main() {
	// 编译前端默认走 AST（同 gox CLI）；GOX_FRONTEND=compiler 可回退旧管线。
	frontast.InstallDefaultFrontend()

	// LSP 长驻进程：调高 GC 目标，降低编辑期高频编译的中止延迟
	// （实测 2000 行单次编译 ~87ms → ~57ms）；用户显式设 GOGC 时不覆盖。
	lsp.TuneGCForLSP()

	checker := buildcheck.New(128)
	// 生成的 Go 声明 go 1.27；显式固定 toolchain，避免默认 go 联网下载卡住。
	// 用户可用环境变量覆盖时，仍以这里为准（LSP 诊断需稳定可复现）。
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")

	var in io.Reader = os.Stdin
	var out io.Writer = os.Stdout
	// 追踪默认开启，日志写到 %TEMP%\gox-lsp-trace.log；设 GOX_LSP_TRACE=off 关闭，
	// 或设为具体路径自定义位置。
	tracePath := filepath.Join(os.TempDir(), "gox-lsp-trace.log")
	switch v := os.Getenv("GOX_LSP_TRACE"); v {
	case "off", "0", "false":
	case "":
	default:
		tracePath = v
	}
	if f, err := os.OpenFile(tracePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644); err == nil {
		fmt.Fprintf(f, "==== gox-lsp started %s pid=%d ====\n",
			time.Now().Format("2006-01-02 15:04:05.000"), os.Getpid())
		in = &traceReader{r: os.Stdin, f: f}
		out = &traceWriter{w: os.Stdout, f: f}
		defer f.Close()
	}

	srv := lsp.NewServer(in, out, checker)

	// 预热：后台先跑一次最小构建，把 GOTOOLCHAIN 固定版本的 stdlib 编译产物
	// 灌进 GOCACHE（冷缓存下用户首次保存的检查要 ~8s，预热后 ~0.4s）。
	// 失败静默：预热只是加速，不影响诊断正确性。
	go func() {
		const warmSrc = `package main

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

func main() {
	_ = []any{errors.New, fmt.Sprint, sort.Ints, strconv.Itoa, strings.TrimSpace}
}
`
		_, _ = checker.Check(context.Background(), warmSrc)
	}()

	if err := srv.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "gox-lsp:", err)
		os.Exit(1)
	}
}

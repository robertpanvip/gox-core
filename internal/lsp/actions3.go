package lsp

// typeDefinition / implementation / 跨文件 rename：与浏览器共用 internal/typecheck。
// rename 采取"全有或全无"的保守接入——所有打开文档都能编译、目标符号确凿命中
// 且存在跨文件语境时才走强类型路径；任一前提不满足即回退原符号表单文件逻辑
// （含枚举成员等特殊形态），零行为回归。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/gxcore"
)

func (s *Server) typeDefinition(body []byte) (any, *RPCError) {
	var p TextDocumentPositionParams
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, &RPCError{Code: -32602, Message: err.Error()}
	}
	d, ok := s.docForURI(p.TextDocument.URI)
	if !ok {
		return nil, nil
	}
	// §10.15：用户包内类型（本地/跨包/点导入/函数返回值推断）走 gxcore 统一核心；
	// 未命中（std/universe/GOROOT）才回退 typecheck 的转译+GOROOT 路径。
	if def := s.gxWorkspace().TypeDefinition(p.TextDocument.URI, p.Position.Line, p.Position.Character); def != nil {
		return Location{
			URI: def.Loc.URI,
			Range: Range{
				Start: Position{Line: def.Loc.Line, Character: def.Loc.Col},
				End:   Position{Line: def.End.Line, Character: def.End.Col},
			},
		}, nil
	}
	off, res, ok := navCompile(d.Text, p.Position.Line, p.Position.Character)
	if !ok {
		return nil, nil
	}
	in := s.navImporter()
	if in == nil {
		return nil, nil
	}
	dd, ok := in.TypeDecl(res.GoSource, off+1)
	if !ok {
		return nil, nil
	}
	if dd.Pkg != "" {
		abs := filepath.Join(runtime.GOROOT(), "src", filepath.FromSlash(dd.Pkg), dd.File)
		if _, err := os.Stat(abs); err != nil {
			return nil, nil
		}
		return Location{URI: pathToFileURI(abs), Range: refRange(dd.Line-1, dd.Col-1, len(dd.Name))}, nil
	}
	gx, ok := res.SourceMap.GoToGx(dd.Line, dd.Col)
	if !ok {
		return nil, nil
	}
	return Location{URI: p.TextDocument.URI, Range: refRange(gx.Line-1, gx.Column-1, len(dd.Name))}, nil
}

func (s *Server) implementation(body []byte) (any, *RPCError) {
	var p TextDocumentPositionParams
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, &RPCError{Code: -32602, Message: err.Error()}
	}
	d, ok := s.docForURI(p.TextDocument.URI)
	if !ok {
		return []Location{}, nil
	}
	// §10.15：用户包内接口实现走 gxcore 轻量类型图；gxcore 命中（非空）即返回。
	// 未命中（std 接口如 io.Reader）回退 typecheck 的 GOROOT 反查。
	if defs := s.gxWorkspace().Implementations(p.TextDocument.URI, p.Position.Line, p.Position.Character); len(defs) > 0 {
		out := make([]Location, 0, len(defs))
		for _, def := range defs {
			out = append(out, Location{
				URI: def.Loc.URI,
				Range: Range{
					Start: Position{Line: def.Loc.Line, Character: def.Loc.Col},
					End:   Position{Line: def.End.Line, Character: def.End.Col},
				},
			})
		}
		return out, nil
	}
	off, res, ok := navCompile(d.Text, p.Position.Line, p.Position.Character)
	if !ok {
		return []Location{}, nil
	}
	in := s.navImporter()
	if in == nil {
		return []Location{}, nil
	}
	decls, ok := in.Implementations(res.GoSource, off+1)
	if !ok {
		return []Location{}, nil
	}
	out := make([]Location, 0, len(decls))
	for _, dd := range decls {
		if dd.Pkg != "" {
			abs := filepath.Join(runtime.GOROOT(), "src", filepath.FromSlash(dd.Pkg), dd.File)
			if _, err := os.Stat(abs); err != nil {
				continue
			}
			out = append(out, Location{URI: pathToFileURI(abs), Range: refRange(dd.Line-1, dd.Col-1, len(dd.Name))})
			continue
		}
		gx, ok := res.SourceMap.GoToGx(dd.Line, dd.Col)
		if !ok {
			continue
		}
		out = append(out, Location{URI: p.TextDocument.URI, Range: refRange(gx.Line-1, gx.Column-1, len(dd.Name))})
	}
	return out, nil
}

// workspaceRename 多文件精确定位；前提不满足返回 false（回退旧路径）。
func (s *Server) workspaceRename(p RenameParams) (WorkspaceEdit, bool) {
	newName := strings.TrimSpace(p.NewName)
	if newName == "" || len(s.docs) < 2 {
		return WorkspaceEdit{}, false
	}
	// P5：多文档 rename 优先走 gxcore.Workspace 精确语义边——声明 + 同包
	// 别的文件里的引用全部纳入，遮蔽由词法作用域引擎隔离（不做按名全局替换）。
	// 负向符号（_/builtin/数字）在 gxcore 未解析，RenameTarget 返回 nil，
	// 落回 rename 主流程的词法守卫报错；enum/std 等未命中时亦回退主流程。
	rt := s.gxWorkspace().RenameTargetAt(p.TextDocument.URI, p.Position.Line, p.Position.Character)
	if rt == nil || rt.Name == "" {
		return WorkspaceEdit{}, false
	}
	changes := map[string][]TextEdit{}
	appendEdit := func(start, end gxcore.FileLoc) {
		if start.URI == "" {
			return
		}
		changes[start.URI] = append(changes[start.URI], TextEdit{
			Range: Range{
				Start: Position{Line: start.Line, Character: start.Col},
				End:   Position{Line: end.Line, Character: end.Col},
			},
			NewText: newName,
		})
	}
	appendEdit(rt.DeclRange.Start, rt.DeclRange.End)
	for _, r := range rt.RefRanges {
		appendEdit(r.Start, r.End)
	}
	if len(changes) == 0 {
		return WorkspaceEdit{}, false
	}
	return WorkspaceEdit{Changes: changes}, true
}

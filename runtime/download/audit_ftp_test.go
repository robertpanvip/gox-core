package download

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

// 评审 P2-#13：解析层接受 ftp:// 并当作可下载直链返回，但下载引擎基于 net/http，
// Go 标准库不支持 FTP —— 解析与引擎语义不一致。期望：解析阶段明确拒绝 FTP，
// 给出清晰错误（指引使用 HTTP/HTTPS 或外部下载器），不返回"看似可下载"的直链。

func TestAudit_FTPRejectedWithClearError(t *testing.T) {
	for _, u := range []string{
		"ftp://example.com/a.zip",
		"FTP://example.com/a.zip",
		"ftp://user:pass@example.com/a.zip",
	} {
		_, err := ResolveURL(u)
		if err == nil {
			t.Fatalf("ResolveURL(%q) 应拒绝 FTP，却成功", u)
		}
		if !errors.Is(err, ErrFTPUnsupported) {
			t.Fatalf("ResolveURL(%q) 应返回 ErrFTPUnsupported, got %v", u, err)
		}
		if !strings.Contains(err.Error(), "FTP") {
			t.Fatalf("错误信息应清晰指出 FTP 不受支持: %v", err)
		}
	}
}

// thunder 链解码后若为 ftp，也应拒绝（还原出的直链同样无法下载）。
func TestAudit_ThunderFTPRejected(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("AAftp://ok/fileZZ"))
	_, err := ResolveURL("thunder://" + encoded)
	if err == nil {
		t.Fatal("thunder 包裹 ftp 应被拒绝")
	}
	if !errors.Is(err, ErrFTPUnsupported) {
		t.Fatalf("thunder 包裹 ftp 应返回 ErrFTPUnsupported, got %v", err)
	}
}

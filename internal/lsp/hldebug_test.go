package lsp

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
)

// documentHighlight 坐标往返探针：请求落在 greet 的不同字符上，检查回投 range。
func TestHighlightDebug(t *testing.T) {
	gx := "package main\n\nimport \"fmt\"\n\npub enum color { red, green, blue }\ntype Status int\ntype Point struct { X int; Y int }\n\npub func greet(name string) string {\n    msg := fmt.Sprintf(\"hi %s\", name)\n    return msg\n}\n\nfunc main() {\n    fmt.Println(greet(\"gox\"), p, c, view)\n}\n"
	lines := strings.Split(gx, "\n")
	fmt.Printf("gx line14(0基)=%q\n", lines[14])
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	s.docs["file:///h.gx"] = &document{Text: gx}
	for _, ch := range []int{16, 20, 21} {
		res, rpcErr := s.documentHighlight([]byte(fmt.Sprintf(`{"textDocument":{"uri":"file:///h.gx"},"position":{"line":14,"character":%d}}`, ch)))
		if rpcErr != nil {
			fmt.Printf("ch=%d ERR %s\n", ch, rpcErr.Message)
			continue
		}
		b, _ := json.Marshal(res)
		fmt.Printf("ch=%d -> %s\n", ch, b)
	}
}

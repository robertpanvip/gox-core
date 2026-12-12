package frontast

import (
	"testing"
)

// interfacePubCases 是旧管线 interface 方法 pub 降级的审计用例（含实现方法名联动）。
var interfacePubCases = []struct {
	name string
	src  string
}{
	{"method-pub", "package main\n\ntype reader interface {\n    pub open() string\n    close()\n}\n\ntype file struct{}\npub func (f file) open() string { return \"x\" }\nfunc (f file) close() {}\n\nvar _ reader = file{}\n\nfunc use(r reader) string { return r.open() }\nfunc main() {}\n"},
	{"method-pub-without-impl", "package main\n\ntype reader interface {\n    pub open() string\n    pub close()\n}\nfunc main() {}\n"},
	{"type-and-methods-pub", "package main\n\npub type reader interface {\n    pub open() string\n    pub read(p []byte) (int, error)\n}\n\ntype file struct{}\npub func (f file) open() string { return \"x\" }\npub func (f file) read(p []byte) (int, error) { return 0, nil }\n\nvar _ reader = file{}\nfunc main() {}\n"},
	{"scan-exports", "package lib\n\npub type reader interface {\n    pub open() string\n    pub read(p []byte) (int, error)\n    close()\n}\n"},
	{"defect-guard", "package iface_pub\n\ntype reader interface {\n    Open() string\n}\ntype file struct{}\nfunc (f file) open() string { return \"x\" }\nvar _ reader = file{}\n"},
}

// TestInterfacePubRoundTrip 验证 interface 声明解析无损（pub 前缀/方法签名 trivia 全保留）。
func TestInterfacePubRoundTrip(t *testing.T) {
	for _, c := range interfacePubCases {
		if got := Print(Parse(c.src)); got != c.src {
			t.Errorf("%s round-trip 不一致\n got: %q\nwant: %q", c.name, got, c.src)
		}
	}
}

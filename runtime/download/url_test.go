package download

import (
	"encoding/base64"
	"errors"
	"testing"
)

func TestResolveHTTP(t *testing.T) {
	for _, u := range []string{
		"http://example.com/a.zip",
		"https://example.com/a.zip",
		"ftp://example.com/a.zip",
	} {
		r, err := ResolveURL(u)
		if err != nil {
			t.Fatalf("ResolveURL(%q) err=%v", u, err)
		}
		if r.URL != u {
			t.Fatalf("ResolveURL(%q).URL=%q", u, r.URL)
		}
		if r.IsP2P {
			t.Fatalf("HTTP 链接不应标记为 P2P: %q", u)
		}
	}
}

func TestResolveThunder(t *testing.T) {
	real := "https://cdn.example.com/file.zip?token=abc"
	encoded := base64.StdEncoding.EncodeToString([]byte("AA" + real + "ZZ"))
	link := "thunder://" + encoded

	r, err := ResolveURL(link)
	if err != nil {
		t.Fatalf("ResolveURL thunder err=%v", err)
	}
	if r.URL != real {
		t.Fatalf("thunder URL=%q, want %q", r.URL, real)
	}
	if r.Scheme != "thunder" {
		t.Fatalf("scheme=%q", r.Scheme)
	}

	// 大写协议头也应识别。
	r2, err := ResolveURL("THUNDER://" + encoded)
	if err != nil || r2.URL != real {
		t.Fatalf("大写 thunder 失败: r=%+v err=%v", r2, err)
	}
}

func TestResolveThunderMalformed(t *testing.T) {
	bad := []string{
		"thunder://",
		"thunder://!!!not-base64!!!",
		"thunder://" + base64.StdEncoding.EncodeToString([]byte("no-aa-zz-wrap")),
		"thunder://" + base64.StdEncoding.EncodeToString([]byte("AAftp://okZZ")), // ftp 合法，下面单测
	}
	// 前三个应报错；最后一个 ftp 应成功（单独验证）。
	for i := 0; i < 3; i++ {
		if _, err := ResolveURL(bad[i]); !errors.Is(err, ErrMalformedLink) {
			t.Fatalf("bad[%d] 应 ErrMalformedLink, got %v", i, err)
		}
	}
	if _, err := ResolveURL("thunder://" + base64.StdEncoding.EncodeToString([]byte("AAftp://ok/fileZZ"))); err != nil {
		t.Fatalf("thunder 包裹 ftp 应成功: %v", err)
	}
}

func TestResolveMagnet(t *testing.T) {
	link := "magnet:?xt=urn:btih:ABCDEF1234567890&dn=My%20File.zip"
	r, err := ResolveURL(link)
	if err != nil {
		t.Fatalf("magnet err=%v", err)
	}
	if !r.IsP2P {
		t.Fatal("magnet 应标记 P2P")
	}
	if r.InfoHash != "ABCDEF1234567890" {
		t.Fatalf("InfoHash=%q", r.InfoHash)
	}
	if r.FileName != "My File.zip" {
		t.Fatalf("FileName=%q", r.FileName)
	}
}

func TestResolveMagnetNoBtih(t *testing.T) {
	if _, err := ResolveURL("magnet:?dn=nohash"); !errors.Is(err, ErrMalformedLink) {
		t.Fatalf("缺 btih 应 ErrMalformedLink, got %v", err)
	}
}

func TestResolveED2K(t *testing.T) {
	link := "ed2k://|file|MyMovie.avi|1234567|AABBCCDDEEFF00112233445566778899|/"
	r, err := ResolveURL(link)
	if err != nil {
		t.Fatalf("ed2k err=%v", err)
	}
	if !r.IsP2P {
		t.Fatal("ed2k 应标记 P2P")
	}
	if r.ED2KName != "MyMovie.avi" || r.ED2KSize != "1234567" ||
		r.ED2KHash != "AABBCCDDEEFF00112233445566778899" {
		t.Fatalf("ed2k 字段错: %+v", r)
	}
}

func TestResolveUnsupported(t *testing.T) {
	if _, err := ResolveURL("mms://example.com/stream"); !errors.Is(err, ErrUnsupportedScheme) {
		t.Fatalf("应 ErrUnsupportedScheme, got %v", err)
	}
	if _, err := ResolveURL("   "); !errors.Is(err, ErrMalformedLink) {
		t.Fatalf("空链接应 ErrMalformedLink, got %v", err)
	}
}

func TestEncodeDecodeProgress(t *testing.T) {
	p := Progress{Loaded: 50, Total: 100, Speed: 1234.5, Percent: 50, Threads: 4, Remaining: 0.04}
	s := EncodeProgress(p)
	got, ok := DecodeProgress(s)
	if !ok {
		t.Fatal("DecodeProgress 失败")
	}
	if got.Loaded != 50 || got.Total != 100 || got.Percent != 50 || got.Threads != 4 {
		t.Fatalf("进度编解码不一致: %+v", got)
	}
	if _, ok := DecodeProgress("bad"); ok {
		t.Fatal("非法 JSON 应 ok=false")
	}
}

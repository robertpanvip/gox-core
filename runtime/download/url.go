// Package download 提供 <downloader> 原语的跨端协议与下载引擎。
//
// 分两档能力（对应设计评估的 A+B 档）：
//   - A 档：HTTP/HTTPS 多线程 Range 分块下载 + 断点续传 + 进度/速度事件 +
//     暂停/恢复/取消。纯 Go 标准库实现，零外部依赖。
//   - B 档：把常见"下载链接"解码为可直接下载的 HTTP(S) 直链——
//     thunder://（迅雷专用链，Base64(AA+url+ZZ)）、ed2k://、magnet:。
//     注意：B 档只做"链接格式还原"，不做 P2P/DHT 下载，也不实现任何
//     网盘私有 API；还原后仍需服务端支持 HTTP Range 才能多线程。
//
// FTP 支持边界（评审 P2-#13）：下载引擎基于 net/http，Go 标准库不支持 FTP。
// ResolveURL 因此明确拒绝 ftp://（含 thunder 还原出的 ftp），返回 ErrFTPUnsupported，
// 不返回"看似可下载实则必然失败"的直链。需要 FTP 时请交由外部下载器（如 aria2）。
//
// 设计边界（务必知悉）：
//   - 本包是纯 Go 引擎，不依赖 UI，不 import scene/app；可在任意后端复用。
//   - 迅雷 P2SP 私有加速协议、网盘非官方 API 不在范围内（复杂度/法律风险极高）。
//   - magnet/ed2k 解码后是"信息哈希/文件哈希"，不是 HTTP 直链，本包明确
//     返回 ErrNeedsP2P，交由宿主决定调用外部下载器（如 aria2）——不在本包下载。
package download

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

var (
	// ErrNeedsP2P 表示链接是 P2P 资源标识（magnet/ed2k），没有 HTTP 直链，
	// 本包不做 P2P 下载，需宿主集成外部下载器。
	ErrNeedsP2P = errors.New("gx/download: 链接需 P2P 下载器（如 aria2），本包不支持")
	// ErrUnsupportedScheme 表示协议不支持。
	ErrUnsupportedScheme = errors.New("gx/download: 不支持的链接协议")
	// ErrFTPUnsupported 表示 FTP 链接不受支持。解析层明确拒绝 FTP：下载引擎基于
	// net/http，Go 标准库不实现 FTP，接受 ftp:// 只会让调用方拿到一个"看似可下载"
	// 却必然在 client.Do 时报 unsupported protocol scheme 的直链（评审 P2-#13）。
	// 调用方据此提示用户改用 HTTP/HTTPS 或交由外部下载器（如 aria2）。
	ErrFTPUnsupported = errors.New("gx/download: FTP 不受支持：下载引擎基于 net/http，不支持 FTP 协议；请改用 HTTP/HTTPS 直链，或交由外部下载器（如 aria2）")
	// ErrMalformedLink 表示链接格式非法。
	ErrMalformedLink = errors.New("gx/download: 链接格式非法")
)

// ResolveResult 是链接解析结果。
type ResolveResult struct {
	// URL 还原后的直链（HTTP/HTTPS；FTP 已被 ResolveURL 拒绝）。IsP2P 为 true 时为空。
	URL string
	// Scheme 原始协议（thunder/ed2k/magnet/http/https；ftp 返回 ErrFTPUnsupported）。
	Scheme string
	// IsP2P 为 true 表示这是 P2P 资源标识，没有直链（magnet/ed2k）。
	IsP2P bool
	// InfoHash magnet 的 btih 信息哈希（IsP2P 且 scheme=magnet 时有值）。
	InfoHash string
	// FileName magnet 的 dn 显示名（若有）。
	FileName string
	// ED2K 字段（IsP2P 且 scheme=ed2k 时有值）。
	ED2KHash string
	ED2KName string
	ED2KSize string
}

// ResolveURL 把各种"下载链接"还原为可直接下载的直链。
//
// 支持：
//   - thunder://  Base64(AA<url>ZZ)，解码后为 http/https 直链
//   - http/https  原样返回
//   - magnet:?xt=urn:btih:<hash>&dn=<name>  解析为 P2P 标识
//   - ed2k://|file|<name>|<size>|<hash>|/  解析为 P2P 标识
//
// 对 magnet/ed2k 返回 IsP2P=true（不视为错误），调用方据此决定交给外部下载器。
// ftp://（含 thunder 还原出的 ftp）返回 ErrFTPUnsupported——引擎不支持 FTP，见包注释。
func ResolveURL(link string) (ResolveResult, error) {
	link = strings.TrimSpace(link)
	if link == "" {
		return ResolveResult{}, ErrMalformedLink
	}
	lower := strings.ToLower(link)

	switch {
	case strings.HasPrefix(lower, "thunder://"):
		return resolveThunder(link[len("thunder://"):])
	case strings.HasPrefix(lower, "magnet:"):
		return resolveMagnet(link)
	case strings.HasPrefix(lower, "ed2k://"):
		return resolveED2K(link)
	case strings.HasPrefix(lower, "ftp://"):
		// 评审 P2-#13：解析层接受 ftp 会误导调用方——下载引擎基于 net/http，
		// 不支持 FTP。明确拒绝并给出清晰指引，保持解析与引擎语义一致。
		return ResolveResult{}, fmt.Errorf("%w: %q", ErrFTPUnsupported, link)
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"):
		return ResolveResult{URL: link, Scheme: schemeOf(link)}, nil
	default:
		return ResolveResult{}, fmt.Errorf("%w: %q", ErrUnsupportedScheme, schemeOf(link))
	}
}

// resolveThunder 解码迅雷专用链。
// 格式："thunder://" + Base64("AA" + 原始URL + "ZZ")。
// 兼容：末尾可能有 "=" 填充；大小写前缀；Base64 内可能出现 URL 安全变体。
func resolveThunder(encoded string) (ResolveResult, error) {
	encoded = strings.TrimSpace(encoded)
	if encoded == "" {
		return ResolveResult{}, ErrMalformedLink
	}
	// 标准 Base64 优先；失败再试 URL 安全 Base64（把 -/_ 还原为 +//）。
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		safe := strings.NewReplacer("-", "+", "_", "/").Replace(encoded)
		decoded, err = base64.URLEncoding.DecodeString(safe)
		if err != nil {
			return ResolveResult{}, fmt.Errorf("%w: thunder base64: %v", ErrMalformedLink, err)
		}
	}
	s := string(decoded)
	if len(s) < 4 || !strings.HasPrefix(s, "AA") || !strings.HasSuffix(s, "ZZ") {
		return ResolveResult{}, fmt.Errorf("%w: thunder 缺少 AA/ZZ 包装", ErrMalformedLink)
	}
	real := s[2 : len(s)-2]
	low := strings.ToLower(real)
	if strings.HasPrefix(low, "ftp://") {
		// 评审 P2-#13：thunder 还原出 ftp 直链同样不可下载，明确拒绝。
		return ResolveResult{}, fmt.Errorf("%w: thunder 解码后为 FTP（引擎不支持）: %q", ErrFTPUnsupported, real)
	}
	if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
		return ResolveResult{}, fmt.Errorf("%w: thunder 解码后不是 HTTP(S) 直链: %q", ErrMalformedLink, real)
	}
	return ResolveResult{URL: real, Scheme: "thunder"}, nil
}

// resolveMagnet 解析 magnet 链接为 P2P 标识（btih 信息哈希 + dn 文件名）。
func resolveMagnet(link string) (ResolveResult, error) {
	raw := strings.TrimPrefix(link, "magnet:")
	raw = strings.TrimPrefix(raw, "?") // magnet:?xt=... 中的 ? 不是 query 分隔符的一部分
	q, err := url.ParseQuery(raw)
	if err != nil {
		return ResolveResult{}, fmt.Errorf("%w: magnet: %v", ErrMalformedLink, err)
	}
	xts := q["xt"]
	var hash string
	for _, xt := range xts {
		if strings.HasPrefix(strings.ToLower(xt), "urn:btih:") {
			hash = xt[len("urn:btih:"):]
			break
		}
	}
	if hash == "" {
		return ResolveResult{}, fmt.Errorf("%w: magnet 缺少 btih", ErrMalformedLink)
	}
	return ResolveResult{
		Scheme: "magnet", IsP2P: true,
		InfoHash: hash, FileName: q.Get("dn"),
	}, nil
}

// resolveED2K 解析 ed2k 链接为 P2P 标识。
// 格式：ed2k://|file|<name>|<size>|<hash>|/
func resolveED2K(link string) (ResolveResult, error) {
	parts := strings.Split(link, "|")
	if len(parts) < 5 || !strings.EqualFold(parts[1], "file") {
		return ResolveResult{}, fmt.Errorf("%w: ed2k 格式: %q", ErrMalformedLink, link)
	}
	return ResolveResult{
		Scheme: "ed2k", IsP2P: true,
		ED2KName: parts[2], ED2KSize: parts[3], ED2KHash: parts[4],
	}, nil
}

func schemeOf(link string) string {
	if i := strings.Index(link, ":"); i > 0 {
		return strings.ToLower(link[:i])
	}
	return ""
}

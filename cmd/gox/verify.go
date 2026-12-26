package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// gox verify：产物一致性校验闸门。
//
// 对每个 .gx 重新转译（与 gox build 同一条契约管线），加禁改声明头后与
// 同目录同名 .go 逐字节比对。任何漂移（手工改了 .go）、缺失（产物被删）、
// 编译失败（.gx 语法/语义错误）都以非零退出，供 CI 与本地 pre-commit 使用：
//
//	gox verify widgets/icon.gx        校验单个文件
//	gox verify widgets                校验目录下全部 .gx（多个目录可并列）
//
// 语义：「.gx 是唯一事实源」。用户只应修改 .gx，.go 一律由编译器生成；
// 手改 .go 会在下次 build 时丢失，verify 负责在更早的环节拦住它。

type verifyStatus int

const (
	verifyOK      verifyStatus = iota // 产物与重新转译结果逐字节一致
	verifyMissing                     // 同名 .go 不存在
	verifyDrift                       // 逐字节不一致（手改/过期产物）
	verifyError                       // .gx 编译失败（语法/语义/闸门）
)

func cmdVerify(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("verify: 需要 <file.gx|dir> 参数（目录会校验其下全部 .gx）")
	}
	var files []string
	for _, a := range args {
		st, err := os.Stat(a)
		if err != nil {
			return fmt.Errorf("verify: %v", err)
		}
		if st.IsDir() {
			gxs, _ := filepath.Glob(filepath.Join(a, "*.gx"))
			sort.Strings(gxs)
			if len(gxs) == 0 {
				return fmt.Errorf("verify: 目录 %s 下没有 .gx 文件", a)
			}
			files = append(files, gxs...)
			continue
		}
		files = append(files, a)
	}

	bad := 0
	for _, gx := range files {
		out := strings.TrimSuffix(gx, ".gx") + ".go"
		status, detail := verifyOne(gx, out, "github.com/robertpanvip/gox-core")
		switch status {
		case verifyOK:
			fmt.Printf("OK     %s\n", filepath.ToSlash(gx))
		case verifyMissing:
			bad++
			fmt.Printf("MISS   %s （产物 %s 不存在，请运行 gox build）\n", filepath.ToSlash(gx), filepath.ToSlash(out))
		case verifyDrift:
			bad++
			fmt.Printf("DRIFT  %s 与 %s 不一致\n%s\n", filepath.ToSlash(gx), filepath.ToSlash(out), detail)
		case verifyError:
			bad++
			fmt.Printf("ERROR  %s 编译失败\n%s\n", filepath.ToSlash(gx), detail)
		}
	}
	if bad > 0 {
		return fmt.Errorf("gox verify：%d/%d 个文件产物不一致（.go 只能由 .gx 生成，请运行 gox build）", bad, len(files))
	}
	fmt.Printf("gox verify：全部 %d 个文件产物一致\n", len(files))
	return nil
}

// verifyOne 重新转译 gxPath 并与 outPath 逐字节比对。
// 编译管线与 cmdBuild 完全同源（同包契约 + 依赖包契约），保证 build 产物
// 与 verify 期望产物恒等；声明头由 prependGeneratedHeader 统一插入。
func verifyOne(gxPath, outPath, module string) (verifyStatus, string) {
	srcBytes, err := os.ReadFile(gxPath)
	if err != nil {
		return verifyError, err.Error()
	}
	src := string(srcBytes)

	contracts := scanSiblingContracts(gxPath)
	importContracts := scanImportContracts(gxPath, src)
	if contracts == nil {
		contracts = importContracts
	} else if importContracts != nil {
		mergeContractSnapshots(contracts, importContracts)
	}
	var res *compiler.CompileResult
	if contracts == nil || contracts.IsEmpty() {
		res, err = compiler.CompileWithModule(gxPath, src, module)
	} else {
		res, err = compiler.CompileWithContracts(gxPath, src, module, contracts)
	}
	if err != nil {
		return verifyError, err.Error()
	}
	if res.InvalidGo {
		return verifyError, "转译产出非法 Go（parse / 语法闸门失败）"
	}
	if err := res.Validate(); err != nil {
		return verifyError, fmt.Sprintf("语法校验失败：%v", err)
	}
	// 注意：GX 语义诊断（如 no-new-variables 误报）是 build 闸门的策略，
	// 不参与 verify 判定——verify 只负责「产物与转译结果是否逐字节一致」，
	// 让产物一致性闸门不因既有诊断误报而整体失效。

	want := []byte(prependGeneratedHeader(res.GoSource, gxPath, nil))
	have, err := os.ReadFile(outPath)
	if err != nil {
		if os.IsNotExist(err) {
			return verifyMissing, ""
		}
		return verifyError, err.Error()
	}
	if bytes.Equal(have, want) {
		return verifyOK, ""
	}
	return verifyDrift, firstDiffSummary(have, want)
}

// firstDiffSummary 返回首个差异行的简要说明（两边各一行，截断到 120 字符）。
func firstDiffSummary(have, want []byte) string {
	haveLines := strings.Split(string(have), "\n")
	wantLines := strings.Split(string(want), "\n")
	n := len(haveLines)
	if len(wantLines) < n {
		n = len(wantLines)
	}
	for i := 0; i < n; i++ {
		if haveLines[i] != wantLines[i] {
			h := haveLines[i]
			w := wantLines[i]
			if len(h) > 120 {
				h = h[:120] + "…"
			}
			if len(w) > 120 {
				w = w[:120] + "…"
			}
			return fmt.Sprintf("  首个差异在第 %d 行：\n    磁盘: %s\n    期望: %s", i+1, h, w)
		}
	}
	if len(haveLines) != len(wantLines) {
		return fmt.Sprintf("  行数不同：磁盘 %d 行，期望 %d 行（前缀一致）", len(haveLines), len(wantLines))
	}
	return "  内容不同（行数与前缀一致）"
}

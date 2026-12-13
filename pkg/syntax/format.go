package syntax

// format.go — Format 实现已迁入 pkg/syntaxapi/format.go（删 syntax 阶段 E-2）。
// 本文件保留转发函数，供 syntax 包的语法测试/对拍基准继续调用。
// JSX 文本解析器独立于 desugar/emit 管线，平移后行为逐字一致：
// 50 个真实 GX 文件 + 原 format_test.go 12 个用例对拍全绿。

import "github.com/robertpanvip/gox-core/pkg/syntaxapi"

// Format 格式化 GX 源码：JSX 区域按统一规则重排，Go 片段做缩进与空白规范化。
func Format(src string) string { return syntaxapi.Format(src) }

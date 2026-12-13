package syntax

// errpos.go — ParseErrorPos 已迁入 pkg/syntaxapi/errpos.go（删 syntax 阶段 E-3）。
// 本文件保留转发函数，供语法测试/对拍基准继续调用。

import "github.com/robertpanvip/gox-core/pkg/syntaxapi"

// ParseErrorPos 解析编译错误里的源码坐标。
func ParseErrorPos(err error) (line, col int, ok bool) { return syntaxapi.ParseErrorPos(err) }

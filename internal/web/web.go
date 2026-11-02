// Package web 内嵌前端页面（顾客 H5 / 管理后台 / 隔空打印页）。
package web

import "embed"

//go:embed customer.html admin.html air.html internal.html
var fs embed.FS

// Asset 返回指定页面内容。
func Asset(name string) ([]byte, error) {
	return fs.ReadFile(name)
}

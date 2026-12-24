//go:build !windows

package main

// Windows 被控端仅在 GOOS=windows 下编译；其他平台保留空入口以便 go test ./... 正常通过。
func main() {}

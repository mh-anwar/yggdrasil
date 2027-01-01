//go:build !linux || (!amd64 && !arm64)

package window

func (*Window) Show() bool { return false }

//go:build !windows

package cli

func enableEscapes() (restore func()) { return func() {} }

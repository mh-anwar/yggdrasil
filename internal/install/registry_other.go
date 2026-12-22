//go:build !windows

package install

func hkcu() Registry { return nil }

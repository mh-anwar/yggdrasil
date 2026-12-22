//go:build unix

package client

import "syscall"

var detached = []*syscall.SysProcAttr{{Setsid: true}}

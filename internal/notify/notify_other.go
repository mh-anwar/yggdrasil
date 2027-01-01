//go:build !linux

package notify

import "context"

func question(context.Context, string, string, string, bool) {}

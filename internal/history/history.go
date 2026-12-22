// Package history keeps one line for each use.
package history

import "github.com/mh-anwar/yggdrasil/internal/proto"

// Read calls yield for each line without its line end, oldest first, until it
// returns false.
func Read(yield func(line []byte) bool) error { return proto.NewError(proto.Internal) }

// Clear deletes the history.
func Clear() error { return proto.NewError(proto.Internal) }

package window

import (
	"context"

	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/rules"
)

// Controls are in-process actions for the native window. The only window
// request exposed over the socket is still an argument-free request to open.
type Controls interface {
	Pending() []proto.Approval
	Answer(string, proto.Answer) error
	Settings() (*rules.Set, string, error)
	Change(proto.Rule, bool) error
	Mode(context.Context, string) error
	Disconnect() error
	CanStopAgents() bool
	Agents(mode string) (bool, error)
}

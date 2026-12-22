package harden

// Process does nothing: a process cannot keep out other programs of its user,
// who owns it and may change its access list.
func Process() {}

// Start calls start.
func Start(start func() error) error { return start() }

// Command ygg is every part of Yggdrasil that is not the extension: the
// command line, the daemon, the browsers' native host and the agents' server.
package main

import (
	"os"

	"github.com/mh-anwar/yggdrasil/internal/cli"
)

func main() { os.Exit(cli.Main(os.Args[1:])) }

// Command letterati-spaced is the daemon inside a Space. The core carries it,
// installs it and starts it; nobody runs it by hand.
package main

import (
	"os"

	"github.com/letterati/letterati/internal/space/daemon"
)

func main() { os.Exit(daemon.Main(os.Args[1:])) }

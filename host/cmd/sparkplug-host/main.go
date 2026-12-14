// Command sparkplug-host runs the Sparkplug Primary Host Application with
// its REST API, WebSocket and web console.
//
//	sparkplug-host                 run the host
//	sparkplug-host user ...        manage console users (see "user help")
//	sparkplug-host version         print the version
package main

import (
	"fmt"
	"log"
	"os"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "user", "users":
			if err := runUserCommand(os.Args[2:], os.Stdin, os.Stdout); err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
				os.Exit(1)
			}
			return
		case "version", "--version", "-v":
			fmt.Println(version)
			return
		case "serve":
		default:
			fmt.Fprintf(os.Stderr, "unknown command %q (want serve, user or version)\n", os.Args[1])
			os.Exit(2)
		}
	}
	if err := serve(); err != nil {
		log.Fatal(err)
	}
}

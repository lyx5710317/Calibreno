// Command fake mirrors the small POSIX scripts used by the plugin tests.
package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

var signedIn = "no"

func main() {
	if len(os.Args) == 1 {
		if signedIn == "yes" {
			fmt.Println("signed in")
		} else {
			fmt.Println("not yet")
		}
		return
	}
	switch os.Args[1] {
	case "sleep":
		time.Sleep(30 * time.Second)
	case "fail":
		fmt.Fprintln(os.Stderr, "bad things")
		os.Exit(3)
	case "env":
		fmt.Println(os.Getenv("FOO"), os.Getenv("HTTPS_PROXY"))
	case "write":
		dir, err := os.Getwd()
		if err != nil || len(os.Args) != 3 || os.WriteFile(os.Args[2], []byte("made\n"), 0600) != nil {
			os.Exit(1)
		}
		fmt.Println(dir)
	default:
		fmt.Println("args:", strings.Join(os.Args[1:], " "))
		io.Copy(os.Stdout, os.Stdin)
		fmt.Println("line two")
	}
}

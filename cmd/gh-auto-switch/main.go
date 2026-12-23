package main

import (
	"os"

	"github.com/xpadev-net/gh-auto-switch/internal/cli"
	"github.com/xpadev-net/gh-auto-switch/internal/shellhook"
)

func main() {
	os.Exit(cli.Run(shellhook.ShimArgs(os.Args[1:]), os.Stdout, os.Stderr))
}

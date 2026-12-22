package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
)

func serveCommand(args []string, out, stderr io.Writer) int {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(stderr)
	runs := flags.String("runs", "", "运行目录")
	workspace := flags.String("workspace", "", "工作区")
	addr := flags.String("addr", "127.0.0.1:0", "本机监听地址")
	if flags.Parse(args) != nil {
		return 2
	}
	if *runs == "" || *workspace == "" || flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	if err := jobs.Recover(*workspace, *runs, branch.RecoveryStore); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serve.Run(ctx, *runs, *workspace, *addr, os.Stdin, out); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	return 0
}

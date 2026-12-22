package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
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
	detach := flags.Bool("detach", false, "接回运行中的核心；没有则启动一个常驻核心")
	resident := flags.Bool("resident", false, "由 -detach 启动，不随标准输入结束")
	if flags.Parse(args) != nil {
		return 2
	}
	if *runs == "" || *workspace == "" || flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	if *detach {
		address, err := serve.Detach(context.Background(), *runs, *workspace, func() (*exec.Cmd, error) {
			exe, err := os.Executable()
			return exec.Command(exe, "serve", "-resident", "-runs", *runs, "-workspace", *workspace, "-addr", *addr), err
		})
		if err == nil {
			err = json.NewEncoder(out).Encode(address)
		}
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		return 0
	}
	if err := jobs.Recover(*workspace, *runs, branch.RecoveryStore); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var in io.Reader = os.Stdin
	if *resident {
		in = nil
	}
	if err := serve.Run(ctx, *runs, *workspace, *addr, in, out); err != nil {
		fmt.Fprintln(stderr, err)
		return serve.ExitCode(err)
	}
	return 0
}

package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, stderr io.Writer) int {
	if len(args) < 2 || args[0] != "baseline" || args[1] != "run" && args[1] != "digest" {
		fmt.Fprintln(stderr, "usage: ariadne baseline {run|digest} -manifest <path> [-runs <dir>]")
		return 2
	}
	flags := flag.NewFlagSet(args[1], flag.ContinueOnError)
	flags.SetOutput(stderr)
	manifest := flags.String("manifest", "", "manifest path")
	var runs string
	if args[1] == "run" {
		flags.StringVar(&runs, "runs", "", "runs directory")
	}
	if err := flags.Parse(args[2:]); err != nil {
		return 2
	}
	if *manifest == "" || args[1] == "run" && runs == "" || flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	var line string
	var err error
	code := 0
	if args[1] == "run" {
		line, code, err = baseline.Run(*manifest, runs)
	} else {
		line, err = baseline.Digest(*manifest)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	fmt.Fprintln(out, line)
	return code
}

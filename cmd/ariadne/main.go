package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

const commands = "usage: ariadne {baseline|branch|contrast|bounds|task|job|serve|start|idea|library|model|experiment|suggestion} ..."

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "supervise" || args[0] == "supervise-hold" || args[0] == "job") {
		return jobCommand(args, out, stderr)
	}
	if len(args) > 0 && (args[0] == "contrast" || args[0] == "bounds") {
		return comparisonCommand(args, out, stderr)
	}
	if len(args) > 0 && args[0] == "branch" {
		return branchCommand(args[1:], out, stderr)
	}
	if len(args) > 0 && args[0] == "task" {
		return taskCommand(args[1:], out, stderr)
	}
	if len(args) > 0 && studyCommands[args[0]] != nil {
		return studyCommand(args, out, stderr)
	}
	if len(args) > 0 && args[0] == "serve" {
		return serveCommand(args[1:], out, stderr)
	}
	if len(args) >= 2 && args[0] == "baseline" && (args[1] == "compare" || args[1] == "accept") {
		return review(args[1:], out, stderr)
	}
	if len(args) < 2 || args[0] != "baseline" || args[1] != "run" && args[1] != "digest" {
		if len(args) > 0 && args[0] == "baseline" {
			fmt.Fprintln(stderr, "usage: ariadne baseline {run|digest|compare|accept} ...")
		} else {
			fmt.Fprintln(stderr, commands)
		}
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

func review(args []string, out, stderr io.Writer) int {
	if len(args) < 2 || args[1] == "" {
		fmt.Fprintln(stderr, "請指定運行目錄")
		return 2
	}
	dir := args[1]
	if args[0] == "compare" {
		if len(args) != 2 {
			fmt.Fprintln(stderr, "usage: ariadne baseline compare <run-dir>")
			return 2
		}
		c, err := baseline.Compare(dir, stderr)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		fmt.Fprintf(out, "runs %s\nnumeric %s\nprovenance %s\nmembership %s\nreproduced %t\n", c.Runs, c.Numeric, c.Provenance, c.Membership, c.Reproduced)
		for _, gap := range c.Gaps {
			fmt.Fprintln(out, gap)
		}
		return 0
	}
	flags := flag.NewFlagSet("accept", flag.ContinueOnError)
	flags.SetOutput(stderr)
	by := flags.String("by", "", "採納人")
	note := flags.String("note", "", "採納說明")
	if err := flags.Parse(args[2:]); err != nil {
		return 2
	}
	if flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	return baseline.AcceptCommand(dir, *by, *note, out, stderr)
}

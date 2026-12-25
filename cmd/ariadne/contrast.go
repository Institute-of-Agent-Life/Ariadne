package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bounds"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
)

// noteShown writes down whose estimates a command is about to print. If that
// fails, it must not print them.
func noteShown(runs, workspace string, seen func(*serve.ShownLog) ([]serve.Seen, error)) error {
	log := serve.OpenShownLog(runs, workspace)
	list, e := seen(log)
	if e == nil && len(list) > 0 {
		if e = os.MkdirAll(workspace, 0700); e == nil {
			e = log.Note("command", list...)
		}
	}
	return e
}

// said does so for an answer that quotes what somebody wrote about a study. An
// error may do so too.
func said(runs, workspace string, study serve.About) func(any, error) (any, error) {
	return func(v any, e error) (any, error) {
		return serve.OpenShownLog(runs, workspace).Said("command", study, v, e)
	}
}

// taskStudy names the study of a task, or none if nobody can tell.
func taskStudy(runs, workspace, task string) serve.About {
	root, e := os.OpenRoot(workspace)
	if e != nil {
		return serve.About{}
	}
	defer root.Close()
	return serve.TaskStudy(root, runs, task)
}

func comparisonCommand(args []string, out, stderr io.Writer) int {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	fail := func(err error) int { fmt.Fprintln(stderr, err); return 2 }
	write := func(v any) int {
		if err := json.NewEncoder(out).Encode(v); err != nil {
			return fail(err)
		}
		return 0
	}
	if args[0] == "bounds" {
		file := flags.String("in", "", "bounds JSON input")
		if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || *file == "" {
			flags.Usage()
			return 2
		}
		f, e := os.Open(*file)
		if e != nil {
			return fail(e)
		}
		defer f.Close()
		var s bounds.Spec
		dec := json.NewDecoder(f)
		dec.DisallowUnknownFields()
		if e = dec.Decode(&s); e != nil {
			return fail(e)
		}
		if dec.Decode(new(any)) != io.EOF {
			return fail(fmt.Errorf("界限輸入包含多餘內容"))
		}
		result, e := bounds.Calculate(s)
		if e != nil {
			return fail(e)
		}
		return write(result)
	}
	var q contrast.Request
	runs := flags.String("runs", os.Getenv("ARIADNE_RUNS"), "published runs directory")
	workspace := flags.String("workspace", os.Getenv("ARIADNE_WORKSPACE"), "branch workspace")
	flags.StringVar(&q.Base, "base", "", "common ancestor run id")
	against := flags.String("against", "", "comma-separated run ids")
	flags.StringVar(&q.Ref, "ref", "", "difference reference run id")
	flags.StringVar(&q.Focus, "focus", "", "unit key")
	flags.StringVar(&q.Trace, "trace", "", "record key")
	flags.StringVar(&q.Sweep, "sweep", "", "sweep id:version")
	grid := flags.String("grid", "", "run ids a,b,ab")
	verify := flags.String("verify", "", "saved contrast JSON")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	if *runs == "" {
		*runs = "runs"
	}
	if *workspace == "" {
		*workspace = "workspace"
	}
	if *verify != "" {
		if q.Base != "" || *against != "" || *grid != "" || q.Sweep != "" || q.Ref != "" || q.Focus != "" || q.Trace != "" {
			return fail(fmt.Errorf("重放只使用表內指定的證據"))
		}
		raw, e := os.ReadFile(*verify)
		if e != nil {
			return fail(e)
		}
		differences, e := contrast.Verify(*runs, *workspace, raw)
		if e != nil {
			fmt.Fprintln(stderr, e)
			return 1
		}
		if code := write(map[string]any{"verified": len(differences) == 0, "differences": differences}); code != 0 {
			return code
		}
		if len(differences) > 0 {
			return 1
		}
		return 0
	}
	if q.Base == "" || *against == "" {
		flags.Usage()
		return 2
	}
	q.Against = strings.Split(*against, ",")
	if *grid != "" {
		q.Grid = strings.Split(*grid, ",")
	}
	result, e := contrast.Generate(*runs, *workspace, q)
	if e == nil {
		e = noteShown(*runs, *workspace, func(*serve.ShownLog) ([]serve.Seen, error) { return serve.SeenIn(result), nil })
	}
	if e != nil {
		return fail(e)
	}
	return write(result)
}

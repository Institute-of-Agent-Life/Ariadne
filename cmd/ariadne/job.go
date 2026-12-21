package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func jobCommand(args []string, out, stderr io.Writer) int {
	fail := func(e error) int { fmt.Fprintln(stderr, e); return 2 }
	op := args[0]
	args = args[1:]
	if op == "supervise-hold" {
		if e := jobs.Hold(); e != nil {
			return fail(e)
		}
		return 0
	}
	supervisor := op == "supervise"
	if !supervisor {
		if len(args) == 0 {
			return fail(fmt.Errorf("job {show|recover|pause|resume|stop|resolve}"))
		}
		op, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet(op, flag.ContinueOnError)
	fs.SetOutput(stderr)
	work := fs.String("workspace", "", "workspace")
	runs := fs.String("runs", "", "runs")
	id := fs.String("job", "", "job id")
	file := fs.String("in", "", "resolution JSON")
	if fs.Parse(args) != nil || *work == "" || fs.NArg() != 0 {
		return 2
	}
	if *runs == "" {
		root, e := os.OpenRoot(*work)
		if e != nil {
			return fail(e)
		}
		s := jobs.Store{Root: root}
		if op == "recover" {
			list, err := s.Active()
			if err != nil {
				root.Close()
				return fail(err)
			}
			for _, j := range list {
				if j.Runs != "" {
					*runs = j.Runs
					break
				}
			}
			if *runs == "" {
				*runs, err = s.RegistrationRuns()
				if err != nil {
					root.Close()
					return fail(err)
				}
			}
			if *runs == "" {
				defer root.Close()
				if e = s.Recover(); e != nil {
					return fail(e)
				}
				return 0
			}
		} else {
			j, err := s.Get(*id)
			if err != nil {
				root.Close()
				return fail(err)
			}
			*runs = j.Runs
			if *runs == "" && !supervisor {
				defer root.Close()
				return applyJob(&s, op, *id, *file, out, fail)
			}
		}
		root.Close()
	}
	d, e := branch.Open(*runs, *work)
	if e != nil {
		return fail(e)
	}
	defer d.Close()
	s := d.Jobs()
	if supervisor {
		in := bufio.NewReader(os.Stdin)
		var nonce string
		var hooks bool
		if _, e = fmt.Fscanln(in, &nonce, &hooks); e != nil {
			return fail(e)
		}
		var hook func(string) error
		if hooks {
			hook = func(stage string) error {
				fmt.Fprintln(out, stage)
				var ok string
				_, e := fmt.Fscanln(in, &ok)
				if e != nil || ok != "ok" {
					return jobs.ErrConflict
				}
				return nil
			}
		}
		if e = d.Supervise(*id, nonce, func() { fmt.Fprintln(out, "ready") }, hook); e != nil {
			return fail(e)
		}
		return 0
	}
	return applyJob(s, op, *id, *file, out, fail)
}

func applyJob(s *jobs.Store, op, id, file string, out io.Writer, fail func(error) int) int {
	var e error
	switch op {
	case "recover":
		e = s.Recover()
	case "show":
	case "pause", "resume", "stop":
		e = s.Control(id, op)
	case "resolve":
		var v jobs.Resolution
		var data []byte
		data, e = os.ReadFile(file)
		if e == nil {
			e = json.Unmarshal(data, &v)
		}
		if e == nil {
			e = s.Resolve(id, v)
		}
	default:
		return 2
	}
	if e != nil {
		return fail(e)
	}
	if id != "" {
		j, e := s.Get(id)
		if e != nil {
			return fail(e)
		}
		if e = json.NewEncoder(out).Encode(j); e != nil {
			return fail(e)
		}
	}
	return 0
}

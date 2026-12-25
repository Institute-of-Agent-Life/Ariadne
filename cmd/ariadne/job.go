package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
)

func jobCommand(args []string, out, stderr io.Writer) int {
	op := args[0]
	fail := func(e error) int {
		fmt.Fprintln(stderr, e)
		if op == "supervise" { // whoever started it has no other way to know
			fmt.Fprintln(out, jobs.Failed+strings.ReplaceAll(e.Error(), "\n", "; "))
		}
		return 2
	}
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
	if (op == "resolve" || op == "show") && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		*id, args = args[0], args[1:]
	}
	if fs.Parse(args) != nil || *work == "" || fs.NArg() != 0 {
		return 2
	}
	if *runs == "" {
		root, e := os.OpenRoot(*work)
		if e != nil {
			return fail(e)
		}
		s := jobs.Store{Root: root}
		policy.Attach(&s, nil)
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
			if os.IsNotExist(err) && (op == "show" || op == "resolve") {
				if c, e := s.Conflict(*id); e == nil {
					j = &c.Registration
					err = nil
				}
			}
			if err != nil {
				root.Close()
				return fail(err)
			}
			*runs = j.Runs
			if *runs == "" && !supervisor {
				defer root.Close()
				return applyJob(&s, "", op, *id, *file, out, fail)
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
	return applyJob(s, *runs, op, *id, *file, out, fail)
}

func applyJob(s *jobs.Store, runs, op, id, file string, out io.Writer, fail func(error) int) int {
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
			e = serve.ResolveJob(s.Root, s, id, v)
		}
	default:
		return 2
	}
	if e != nil {
		return fail(e)
	}
	if id != "" {
		j, e := s.Get(id)
		if os.IsNotExist(e) && (op == "show" || op == "resolve") {
			c, err := s.Conflict(id)
			if err != nil {
				return fail(err)
			}
			var value any = c
			if op == "resolve" {
				value = c.Resolution
			}
			if value, err = jobSaid(s, runs, c.Registration.TaskID, value); err != nil {
				return fail(err)
			}
			if err = json.NewEncoder(out).Encode(value); err != nil {
				return fail(err)
			}
			return 0
		}
		if e != nil {
			return fail(e)
		}
		if op == "show" && j.Waiting == "paused" {
			if r, err := policy.RiskState(s, j.ID); err == nil {
				if r.ReviewOf != "" {
					who := j.Executor
					if x, e := policy.Remeasure(s, j.Executor, nil); e == nil {
						who = fmt.Sprintf("%s/%s (%s)", x.Model.Vendor, x.Model.Name, who)
					}
					j.Note = fmt.Sprintf("待研究者批准複核 %s → %s", who, r.ReviewOf)
				} else {
					j.Note = string(r.Status) + " " + r.Reason
				}
			}
		}
		if op == "show" && j.Conditions != nil && j.Conditions.RandomBasis == "declared" {
			j.Note = strings.TrimSpace(j.Note + " 沒有隨機性由宣告者聲明，未經核驗")
		}
		value, e := jobSaid(s, runs, j.TaskID, j)
		if e != nil {
			return fail(e)
		}
		if e = json.NewEncoder(out).Encode(value); e != nil {
			return fail(e)
		}
	}
	return 0
}

// jobSaid knows no results without the runs, and then it cannot tell one.
func jobSaid(s *jobs.Store, runs, task string, v any) (any, error) {
	if runs == "" {
		return v, nil
	}
	return said(runs, s.Root.Name(), serve.TaskStudy(s.Root, runs, task))(v, nil)
}

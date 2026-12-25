package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
)

// taskInput is the file that describes a task or a capability test.
type taskInput struct {
	RequestID string        `json:"request_id"`
	Study     string        `json:"study"`
	Base      string        `json:"base_run"`
	Fields    egress.Fields `json:"fields"`
	Selection string        `json:"selection"`
	Goal      string        `json:"goal"`
	By        string        `json:"by"`
	Limits    agent.Limits  `json:"limits"`
	// Proposal is previewed by a capability test.
	Proposal string `json:"proposal"`
}

func (x taskInput) request(s model.Settings) agent.Request {
	return agent.Request{RequestID: x.RequestID, Settings: s, Study: x.Study, Base: x.Base, Fields: x.Fields, Selection: x.Selection, Goal: x.Goal, By: x.By, Limits: x.Limits, Proposal: x.Proposal}
}

type taskCreated struct {
	TaskID string `json:"task_id"`
}

func taskCommand(args []string, out, stderr io.Writer) int {
	value, e := taskAction(args, stderr)
	if e == nil {
		e = json.NewEncoder(out).Encode(value)
	}
	if e != nil {
		fmt.Fprintln(stderr, e)
		return 2
	}
	return 0
}

// taskAction leaves policies, authorizations and adoptions to the researcher's
// own entries.
func taskAction(args []string, stderr io.Writer) (any, error) {
	usage := errors.New("usage: ariadne task {probe|capability|create|run|list|show|input|stop|continue} -runs DIR -workspace DIR ...")
	if len(args) == 0 {
		return nil, usage
	}
	action := args[0]
	flags := flag.NewFlagSet("task "+action, flag.ContinueOnError)
	flags.SetOutput(stderr)
	need := map[string]*string{}
	text := func(name, help string) *string {
		v := flags.String(name, "", help)
		need[name] = v
		return v
	}
	runs, workspace := text("runs", "published runs directory"), text("workspace", "workspace directory")
	var channel, in, task, study, synthetic, sample, request, words *string
	var seen string
	switch action {
	case "probe":
		channel, study = text("channel", "channel settings file"), text("study", "study id")
		synthetic = text("synthetic", "true for a synthetic study, false for a real one")
	case "capability":
		channel, in, sample = text("channel", "channel settings file"), text("in", "JSON request path"), text("sample", "sample records file")
	case "create":
		channel, in = text("channel", "channel settings file"), text("in", "JSON request path")
		flags.StringVar(&seen, "copy", "", "sha256 of the visible copy; without it nothing is created")
	case "continue":
		channel, in, task = text("channel", "settings file of the new channel"), text("in", "JSON request path with request_id, by and limits"), text("task", "task id")
	case "input":
		task, request, words = text("task", "task id"), text("request-id", "stable request id"), text("text", "instruction for the next turn")
	case "run", "show", "stop":
		task = text("task", "task id")
	case "list":
	default:
		return nil, usage
	}
	if e := flags.Parse(args[1:]); e != nil {
		return nil, e
	}
	for name, v := range need {
		if *v == "" {
			return nil, fmt.Errorf("%w：缺 -%s", usage, name)
		}
	}
	if flags.NArg() != 0 || synthetic != nil && *synthetic != "true" && *synthetic != "false" {
		return nil, usage
	}
	var q agent.Request
	if channel != nil {
		s, e := model.Load(*channel)
		if e != nil {
			return nil, e
		}
		var x taskInput
		if in != nil {
			if e = branchInput(*in, &x); e != nil {
				return nil, e
			}
		}
		q = x.request(s)
		q.Copy = seen
	}
	r, e := agent.Open(*runs, *workspace)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	switch action {
	case "probe":
		return r.Probe(ctx, q.Settings, refs.Study{ID: *study, Synthetic: *synthetic == "true"})
	case "capability":
		raw, e := os.ReadFile(*sample)
		if e != nil {
			return nil, e
		}
		q.Sample = string(raw)
		return said(*runs, *workspace, serve.OpenShownLog(*runs, *workspace).StudyOf(q.Base))(r.Capability(ctx, q))
	case "create":
		if q.Copy == "" {
			shown, e := r.Preview(q)
			if e != nil {
				return nil, e
			}
			return map[string]any{"created": false, "visible_copy": shown}, nil
		}
		id, e := r.Create(q)
		return taskCreated{id}, e
	case "continue":
		id, e := r.Continue(*task, q)
		return taskCreated{id}, e
	case "input":
		return r.AddInput(*task, *request, *words)
	case "run":
		return said(*runs, *workspace, taskStudy(*runs, *workspace, *task))(r.Advance(ctx, *task))
	case "stop":
		if e = r.Stop(*task); e != nil {
			return nil, e
		}
		fallthrough
	case "show":
		return said(*runs, *workspace, taskStudy(*runs, *workspace, *task))(r.Show(*task))
	}
	ids, e := r.Tasks()
	if e != nil {
		return nil, e
	}
	list := []any{}
	for _, id := range ids {
		v, e := r.Show(id)
		if e != nil {
			return nil, e
		}
		one, e := said(*runs, *workspace, serve.About{ID: v.Task.Study, Kind: v.Task.Synthetic})(map[string]any{"task": v.Task, "kind": v.Spec.Kind, "stopped": v.Stopped, "turns": len(v.Turns), "usage": v.Usage, "evidence": v.Evidence}, nil)
		if e != nil {
			return nil, e
		}
		list = append(list, one)
	}
	return map[string]any{"tasks": list}, nil
}

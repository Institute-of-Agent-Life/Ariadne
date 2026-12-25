package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
)

func branchCommand(args []string, out, stderr io.Writer) int {
	value, e := branchAction(args, stderr)
	if e != nil {
		var stale *decision.Stale
		if errors.As(e, &stale) {
			json.NewEncoder(out).Encode(stale.Preview)
		}
		fmt.Fprintln(stderr, e)
		return 2
	}
	if e = json.NewEncoder(out).Encode(value); e != nil {
		fmt.Fprintln(stderr, e)
		return 2
	}
	if r, ok := value.(*branch.Result); ok && r.Status != "succeeded" {
		return 1
	}
	return 0
}
func branchAction(args []string, prompt io.Writer) (any, error) {
	usage := errors.New("usage: ariadne branch {propose|preview|authorize|run|sweep create|sweep run|sweep summary|judge|adopt} -runs DIR -workspace DIR ...")
	if len(args) == 0 {
		return nil, usage
	}
	action, args := args[0], args[1:]
	if action == "sweep" {
		if len(args) == 0 {
			return nil, usage
		}
		action += " " + args[0]
		args = args[1:]
	}
	flags := flag.NewFlagSet("branch "+action, flag.ContinueOnError)
	flags.SetOutput(prompt)
	runs := flags.String("runs", "", "published runs directory")
	workspace := flags.String("workspace", "", "workspace directory")
	var file, proposal, auth, request, by, note, base, lever, each, sweep, run, preview string
	var version, limit int
	switch action {
	case "propose", "judge":
		flags.StringVar(&file, "in", "", "JSON request path")
	case "sweep create":
		flags.StringVar(&base, "base", "", "base run id")
		flags.StringVar(&lever, "lever", "", "restore")
		flags.StringVar(&each, "each", "", "unit")
	case "sweep run", "sweep summary", "run", "preview", "authorize", "adopt":
		if action == "authorize" || strings.HasPrefix(action, "sweep ") {
			flags.StringVar(&sweep, "sweep", "", "sweep id")
		}
		if !strings.HasPrefix(action, "sweep ") {
			flags.StringVar(&proposal, "proposal", "", "proposal id")
		}
		if action == "adopt" || action == "authorize" || action == "run" {
			flags.StringVar(&by, "by", "", "researcher name")
		}
		if action == "adopt" {
			flags.StringVar(&run, "run", "", "derived run id")
			flags.StringVar(&preview, "preview", "", "digest of the decision preview to confirm; if it does not match, the current preview is printed and nothing is adopted")
		}
		if action == "run" || action == "sweep run" || action == "sweep summary" {
			flags.StringVar(&auth, "authorization", "", "authorization id")
		}
		if action == "run" || action == "sweep run" || action == "adopt" {
			flags.StringVar(&request, "request-id", "", "stable execution request id")
		}
		if action == "authorize" {
			flags.IntVar(&version, "preview", 0, "completed preview version")
			flags.StringVar(&file, "in", "", "JSON array of authorization items")
			flags.StringVar(&note, "note", "", "authorization note")
			flags.IntVar(&limit, "limit", 1, "limit per item")
		}
	default:
		return nil, usage
	}
	if e := flags.Parse(args); e != nil {
		return nil, e
	}
	if flags.NArg() != 0 || *runs == "" || *workspace == "" {
		flags.Usage()
		return nil, usage
	}
	// An empty value is a mistake of the caller, not an omitted flag.
	given := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	d, e := branch.Open(*runs, *workspace)
	if e != nil {
		return nil, e
	}
	defer d.Close()
	switch action {
	case "propose":
		var in branch.Input
		if e = branchInput(file, &in); e != nil {
			return nil, e
		}
		return quoted(*runs, *workspace)(d.Propose(in))
	case "judge":
		var in branch.JudgmentInput
		if e = branchInput(file, &in); e != nil {
			return nil, e
		}
		return quoted(*runs, *workspace)(d.Judge(in))
	case "preview":
		return d.Preview(proposal)
	case "authorize":
		if limit < 1 || strings.TrimSpace(by) == "" {
			return nil, usage
		}
		items := []branch.Item{{Proposal: proposal, Version: version, Sweep: sweep}}
		if file != "" {
			if proposal != "" || version != 0 || sweep != "" {
				return nil, usage
			}
			if e = branchInput(file, &items); e != nil {
				return nil, e
			}
		}
		pinned, e := d.AuthorizationItems(items, limit)
		if e != nil {
			return nil, e
		}
		info, e := os.Stdin.Stat()
		if e != nil || info.Mode()&os.ModeCharDevice == 0 {
			return nil, errors.New("必须由研究者在终端确认授权")
		}
		if e = json.NewEncoder(prompt).Encode(pinned); e != nil {
			return nil, e
		}
		fmt.Fprintf(prompt, "授权人 %s，每项上限 %d（扫描按键）。请输入「我授权运行这些提案」确认：", by, limit)
		line, e := bufio.NewReader(os.Stdin).ReadString('\n')
		if e != nil || strings.TrimSpace(line) != "我授权运行这些提案" {
			return nil, errors.New("未确认授权")
		}
		return d.Authorize(by, note, pinned, limit)
	case "run":
		return d.Run(branch.Request{Proposal: proposal, Authorization: auth, RequestID: request, RequestedBy: by})
	case "sweep create":
		return d.CreateSweep(base, lever, each)
	case "sweep run":
		return quoted(*runs, *workspace)(d.RunSweep(sweep, auth, request))
	case "sweep summary":
		return quoted(*runs, *workspace)(d.Summary(sweep, auth))
	case "adopt":
		if !given["request-id"] {
			request = branch.NewRequestID()
			// An adoption that is cut off is finished by sending it again, so
			// nothing starts before the researcher has its id.
			if _, e = fmt.Fprintln(prompt, "-request-id", request); e != nil {
				return nil, e
			}
		}
		if !given["preview"] {
			return quoted(*runs, *workspace)(d.AdoptRequest(request, proposal, run, by))
		}
		return confirmAdoption(d, serve.OpenShownLog(*runs, *workspace), request, proposal, run, by, preview)
	}
	return nil, usage
}

// quoted is said for what is about a proposal, which says itself what it is about.
func quoted(runs, workspace string) func(any, error) (any, error) {
	return func(v any, e error) (any, error) {
		if e == nil {
			e = serve.OpenShownLog(runs, workspace).Quoted("command", v)
		}
		if e != nil {
			return nil, e
		}
		return v, nil
	}
}

func confirmAdoption(d *branch.Dispatcher, log *serve.ShownLog, request, proposal, run, by, preview string) (any, error) {
	p, e := d.Proposal(proposal)
	if e != nil {
		return nil, e
	}
	f, e := d.Facts(run)
	if e != nil {
		return nil, e
	}
	done, e := decision.Decide(d, decision.Request{RequestID: request, Study: f.Study, Kind: record.AdoptException, By: by, Reason: p.Reason, PreviewSHA256: preview,
		Exception: &record.Exception{Proposal: proposal, Run: run}, Entry: record.EntryCLI})
	var stale *decision.Stale
	if errors.As(e, &stale) { // the preview is printed too
		if bad := log.NoteReply("command", serve.Whole(f.Study), stale.Preview); bad != nil {
			return nil, bad
		}
	}
	return log.Said("command", serve.Whole(f.Study), done, e)
}

func branchInput(file string, dst any) error {
	f, e := os.Open(file)
	if e != nil {
		return e
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if e = dec.Decode(dst); e != nil {
		return e
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("请求中有多余内容")
	}
	return nil
}

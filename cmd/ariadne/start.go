package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
)

// study is the study that a command is about, with the stores of its workspace.
type study struct {
	context.Context
	*serve.Bench
	refs.Study
}

// action declares the flags of one command and returns what it does.
type action func(*flag.FlagSet) func(study) (any, error)

// studyCommands are the commands about a study. They ask the routes that the
// window uses, as the same researcher.
var studyCommands = map[string]map[string]action{
	"start":      {"": startAction, "files": startFiles},
	"idea":       {"": ideaAction},
	"library":    libraryActions,
	"model":      modelActions,
	"experiment": experimentActions,
	"suggestion": suggestionActions,
}

func studyCommand(args []string, out, stderr io.Writer) int {
	group, name, rest := args[0], "", args[1:]
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		name, rest = rest[0], rest[1:]
	}
	do := studyCommands[group][name]
	if do == nil {
		names := slices.Sorted(maps.Keys(studyCommands[group]))
		fmt.Fprintf(stderr, "usage: ariadne %s {%s} -runs DIR -workspace DIR -study ID [-synthetic] ...\n", group, strings.Join(names, "|"))
		return 2
	}
	flags := flag.NewFlagSet(strings.TrimSpace(group+" "+name), flag.ContinueOnError)
	flags.SetOutput(stderr)
	runs := flags.String("runs", "", "运行目录")
	workspace := flags.String("workspace", "", "工作区")
	id := flags.String("study", "", "研究编号")
	synthetic := flags.Bool("synthetic", false, "合成研究")
	run := do(flags)
	if flags.Parse(rest) != nil {
		return 2
	}
	if *runs == "" || *workspace == "" || flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	value, e := onBench(*runs, *workspace, stderr, func(b *serve.Bench) (any, error) {
		v, e := run(study{ctx, b, refs.Study{ID: *id, Synthetic: *synthetic}})
		return b.Shown.Said("task", *id, v, e) // some of them read the stores themselves
	})
	if e == nil {
		e = json.NewEncoder(out).Encode(value)
	}
	if e != nil {
		fmt.Fprintln(stderr, serve.Explain(e))
		return 2
	}
	return 0
}

// onBench opens the stores and first finishes what was interrupted. What cannot be
// finished is told, as the core does when it starts. It only keeps its own study
// from being used.
func onBench(runs, workspace string, stderr io.Writer, f func(*serve.Bench) (any, error)) (any, error) {
	d, e := branch.Open(runs, workspace)
	if e != nil {
		return nil, e
	}
	defer d.Close()
	b, e := serve.OpenBench(d, runs, workspace)
	if e != nil {
		return nil, e
	}
	defer b.Close()
	if e = b.Recover(); e != nil {
		fmt.Fprintln(stderr, "未能补完全部中断的写入：", serve.Explain(e))
	}
	return f(b)
}

// get reads a route. The parameters come in pairs, and an empty one is left out.
func (s study) get(path string, pairs ...string) (any, error) {
	q := url.Values{"study": {s.ID}, "synthetic": {strconv.FormatBool(s.Synthetic)}}
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			q.Set(pairs[i], pairs[i+1])
		}
	}
	return s.Do(s.Context, http.MethodGet, path, q, nil)
}

// post writes with the body of the route. Without a request id it gets one that
// follows from what is asked, so the same command again changes nothing.
func (s study) post(path string, body map[string]any) (any, error) {
	body["study"] = s.Study
	if body["request_id"] == nil {
		raw, e := json.Marshal(body)
		if e != nil {
			return nil, e
		}
		body["request_id"] = fmt.Sprintf("cli-%x", sha256.Sum256(append([]byte(path+"\n"), raw...)))[:36]
	}
	return s.ask(path, body)
}

// ask is for a question whose body has no request id.
func (s study) ask(path string, body map[string]any) (any, error) {
	body["study"] = s.Study
	raw, e := json.Marshal(body)
	if e != nil {
		return nil, e
	}
	return s.Do(s.Context, http.MethodPost, path, nil, raw)
}

// body reads the JSON object of a request from a file. If it names a study, that
// has to be the one of the command.
func (s study) body(file string) (map[string]any, error) {
	raw, e := os.ReadFile(file)
	if e != nil {
		return nil, e
	}
	if e = refs.Reserved(raw, nil); e != nil {
		return nil, e
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.UseNumber()
	var out map[string]any
	if e = d.Decode(&out); e != nil || out == nil {
		return nil, errors.Join(errors.New("输入文件必须是一个 JSON 对象"), e)
	}
	if named, there := out["study"]; there {
		if !reflect.DeepEqual(named, map[string]any{"id": s.ID, "synthetic": s.Synthetic}) {
			return nil, errors.New("输入文件写明的研究与 -study、-synthetic 不同，或没有写明是否合成研究")
		}
	}
	return out, nil
}

// listOr lists a kind of object, or writes one when there is an input file.
func listOr(path string) action {
	return func(flags *flag.FlagSet) func(study) (any, error) {
		in := flags.String("in", "", "请求的 JSON 文件；不给则列出现有内容")
		id := flags.String("id", "", "只列出这一个")
		version := flags.String("version", "", "列出这一版")
		return func(s study) (any, error) {
			if *in == "" {
				return s.get(path, "id", *id, "version", *version)
			}
			q, e := s.body(*in)
			if e != nil {
				return nil, e
			}
			return s.post(path, q)
		}
	}
}

// onOne sends an input file to a route that names an object.
func onOne(before, after string, send func(study, string, map[string]any) (any, error)) action {
	return func(flags *flag.FlagSet) func(study) (any, error) {
		id := flags.String("id", "", "对象编号")
		in := flags.String("in", "", "请求的 JSON 文件")
		return func(s study) (any, error) {
			q, e := s.body(*in)
			if e != nil {
				return nil, e
			}
			return send(s, before+"/"+*id+"/"+after, q)
		}
	}
}

// startAction writes one sentence, which is all that a study needs to begin.
func startAction(flags *flag.FlagSet) func(study) (any, error) {
	question := flags.String("question", "", "一句话的研究问题")
	rest := listOr("starts")(flags)
	return func(s study) (any, error) {
		switch {
		case *question != "":
			return s.post("starts", map[string]any{"kind": "question", "original": *question})
		case s.ID == "":
			return s.Do(s.Context, http.MethodGet, "starts", nil, nil)
		}
		return rest(s)
	}
}

func startFiles(flags *flag.FlagSet) func(study) (any, error) {
	in := flags.String("in", "", "文件清单的 JSON 文件")
	return func(s study) (any, error) {
		q, e := s.body(*in)
		if e != nil {
			return nil, e
		}
		return s.post("starts/"+s.ID+"/files", q)
	}
}

// ideaAction puts a sentence next to the present version of the start.
func ideaAction(flags *flag.FlagSet) func(study) (any, error) {
	text := flags.String("text", "", "想到的一句话，挂在研究起点旁")
	rest := listOr("ideas")(flags)
	return func(s study) (any, error) {
		if *text == "" {
			return rest(s)
		}
		start, e := s.object("start", refs.Sole, "")
		if e != nil {
			return nil, e
		}
		return s.post("ideas", map[string]any{"text": *text, "anchor": start.Ref})
	}
}

// object reads a version of something, or the latest one.
func (s study) object(kind, id, version string) (o refs.Object, e error) {
	n, e := s.number(version)
	if e != nil {
		return o, e
	}
	e = s.Journal.Read(s.Study, []refs.Lock{refs.Library, refs.Models}, func(v *refs.View) (e error) {
		if n > 0 {
			o, e = v.Version(kind, id, n)
		} else {
			o, e = v.Latest(kind, id)
		}
		return e
	})
	return o, e
}

func (study) number(version string) (int, error) {
	if version == "" {
		return 0, nil
	}
	n, e := strconv.Atoi(version)
	if e != nil || n < 1 {
		return 0, refs.ErrInvalid
	}
	return n, nil
}

// reads takes a request apart as its route does.
func (s study) reads(q map[string]any, out any) error {
	q = maps.Clone(q)
	delete(q, "study")
	raw, e := json.Marshal(q)
	if e == nil {
		e = serve.Named(raw)
	}
	if e != nil {
		return e
	}
	return refs.Parse(raw, out)
}

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline/baselinetest"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/suggest"
)

type object = map[string]any

// terminal gives the commands of a researcher, in one workspace.
type terminal struct {
	*testing.T
	runs, work, in string
}

var synthetic = refs.Study{ID: "p10-literature", Synthetic: true}

// archived is the study of the runs that the command tests make.
var archived = refs.Study{ID: "t01", Synthetic: true}

func newTerminal(t *testing.T) *terminal {
	x := &terminal{t, filepath.Join(t.TempDir(), "runs"), t.TempDir(), filepath.Join(t.TempDir(), "in.json")}
	x.check(os.Mkdir(x.runs, 0700))
	return x
}

func (x *terminal) check(e error) {
	x.Helper()
	if e != nil {
		x.Fatal(e)
	}
}

func (x *terminal) run(words string, more ...string) (int, string, string) {
	args := append(strings.Fields(words), "-runs", x.runs, "-workspace", x.work, "-study", synthetic.ID, "-synthetic")
	var out, log bytes.Buffer
	code := run(append(args, more...), &out, &log)
	return code, out.String(), log.String()
}

// do runs a command twice. The second time gives the same answer.
func (x *terminal) do(words string, more ...string) object {
	x.Helper()
	code, out, log := x.run(words, more...)
	if code != 0 {
		x.Fatalf("%s %v: exit %d %s", words, more, code, log)
	}
	if _, again, log := x.run(words, more...); again != out {
		x.Fatalf("%s: another answer the second time: %s %s", words, again, log)
	}
	var v object
	x.check(json.Unmarshal([]byte(out), &v))
	return v
}

func (x *terminal) refuse(says, words string, more ...string) {
	x.Helper()
	code, out, log := x.run(words, more...)
	if code == 0 || out != "" || !strings.Contains(log, says) {
		x.Errorf("%s %v: exit %d, out %s, log %s, want %s", words, more, code, out, log, says)
	}
}

func (x *terminal) file(body object) string {
	x.Helper()
	raw, e := json.Marshal(body)
	x.check(e)
	x.check(os.WriteFile(x.in, raw, 0600))
	return x.in
}

func with(a, b object) object {
	out := maps.Clone(a)
	maps.Copy(out, b)
	return out
}

func first(x *terminal, of object, name string) object {
	x.Helper()
	list, _ := of[name].([]any)
	if len(list) == 0 {
		x.Fatalf("no %s in %v", name, of)
	}
	return list[0].(object)
}

// A researcher gets from one sentence to the draft of an experiment.
func TestStudyCommands(t *testing.T) {
	x := newTerminal(t)
	line, code, e := baseline.Run("../../examples/p10-literature/full.manifest.json", x.runs)
	if e != nil || code != 0 {
		t.Fatal(line, e)
	}
	id := strings.Fields(line)[1]

	x.do("start", "-question", "回覆快慢会影响拥有感吗？")
	x.refuse("版本", "start", "-question", "另一句话")
	if got := x.do("start"); len(got["objects"].([]any)) != 1 {
		t.Fatal(got)
	}
	x.do("start files", "-in", x.file(object{"base_version": 1, "files": []object{{"name": "a.csv", "bytes": 3, "sha256": strings.Repeat("a", 64)}}}))
	x.refuse("版本", "start files", "-in", x.file(object{"base_version": 1, "files": []object{{"name": "b.csv", "bytes": 3, "sha256": strings.Repeat("a", 64)}}}))
	x.do("idea", "-text", "是不是价格造成的")
	x.refuse("text", "idea", "-in", x.file(object{"text": " ", "anchor": first(x, x.do("start"), "objects")["ref"]}))
	if got := x.do("idea"); len(got["objects"].([]any)) != 1 {
		t.Fatal(got)
	}

	article := filepath.Join(t.TempDir(), "a.txt")
	x.check(os.WriteFile(article, []byte("第一段说明样本。\n回覆越慢，拥有感越低。"), 0600))
	source := x.do("library import", "-file", article, "-in", x.file(object{"id": "a", "title": "合成文章", "authors": []string{"合成作者"}, "edition": "published"}))["ref"]
	x.refuse("", "library import", "-file", filepath.Join(t.TempDir(), "none.txt"), "-in", x.in)
	passage := x.do("library passages", "-in", x.file(object{"id": "p", "source": source, "loc": object{"page": 1, "paragraph": 2}, "quote": "回覆越慢", "span": []int{0, 4}}))["ref"]
	x.refuse("", "library passages", "-in", x.file(object{"id": "q", "source": with(source.(object), object{"id": "none"}), "loc": object{"page": 1, "paragraph": 2}, "quote": "回覆越慢", "span": []int{0, 4}}))
	claim := object{"id": "c", "text": "回覆慢时拥有感较低", "relation": "association", "scope": object{"design": "survey"}, "strength": "moderate", "measurable": "pending", "passages": []object{{"ref": passage, "role": "support"}}}
	x.do("library claims", "-in", x.file(claim))
	x.refuse("relation", "library claims", "-in", x.file(with(claim, object{"id": "d", "relation": "proof"})))
	x.do("library adopt", "-id", "c", "-in", x.file(object{"base_version": 1, "reason": "看过原文"}))
	x.refuse("版本", "library adopt", "-id", "c", "-in", x.file(object{"base_version": 1, "reason": "再看一次"}))
	x.refuse("decided_by", "library adopt", "-id", "c", "-in", x.file(object{"base_version": 2, "reason": "x", "decided_by": "researcher"}))
	if got := first(x, x.do("library claims"), "claims"); got["usable"].(object)["ok"] != true {
		t.Fatal(got)
	}

	x.refuse("找不到", "library adopt", "-in", x.file(object{"base_version": 1, "reason": "没有编号"}))
	// Which of two values was meant is anyone's guess.
	twice, e := os.ReadFile(x.file(with(claim, object{"id": "e"})))
	x.check(e)
	x.check(os.WriteFile(x.in, append([]byte(`{"id":"f",`), twice[1:]...), 0600))
	x.refuse("", "library claims", "-in", x.in)
	x.check(os.WriteFile(x.in, []byte(`[]`), 0600))
	x.refuse("", "library claims", "-in", x.in)

	nodes := []object{}
	for _, name := range []string{"speed", "resp", "trust"} {
		c := x.do("model construct", "-in", x.file(object{"id": name, "name": name}))
		nodes = append(nodes, object{"id": name, "construct": c["ref"]})
	}
	at := object{"study": synthetic, "kind": "run", "id": id, "version": 0, "sha256": strings.Fields(line)[3]}
	measures := []any{}
	for i, name := range []string{"speed", "resp"} {
		m := x.do("model measure", "-in", x.file(object{"id": name, "construct": nodes[i]["construct"], "kind": "column", "column": object{"run": at, "file": "data/panel.csv", "column": name, "variable": ""}}))
		measures = append(measures, m["ref"])
	}
	x.refuse("column", "model measure", "-in", x.file(object{"construct": nodes[0]["construct"], "kind": "column", "column": object{"run": at, "file": "data/panel.csv", "column": "none", "variable": ""}}))
	x.refuse("name", "model construct", "-in", x.file(object{"name": ""}))
	x.do("model create", "-in", x.file(object{"id": "m", "nodes": nodes[:2], "edges": []object{{"id": "speed-resp", "from": "speed", "to": "resp", "expected": "+"}}}))
	op := object{"kind": "insert_mediator", "edge": "speed-resp", "node": nodes[2], "keep_direct": true}
	shown := x.do("model preview", "-id", "m", "-in", x.file(object{"base_version": 1, "op": op}))
	x.refuse("", "model preview", "-id", "none", "-in", x.in)
	confirm := object{"base_version": 1, "op": op, "preview_sha256": shown["preview_sha256"], "rerun": []string{}, "reason": "想看是否经过信任"}
	x.refuse("预览", "model apply", "-id", "m", "-in", x.file(with(confirm, object{"preview_sha256": strings.Repeat("0", 64)})))
	x.do("model apply", "-id", "m", "-in", x.file(confirm))
	now := x.do("model show", "-id", "m")
	if now["latest"] != 2.0 || x.do("model show", "-id", "m", "-version", "1")["ref"].(object)["version"] != 1.0 {
		t.Fatal(now)
	}
	x.refuse("", "model show", "-id", "none")
	if got := x.do("model equations", "-id", "m"); len(got["equations"].([]any)) != 2 {
		t.Fatal(got)
	}
	x.refuse("", "model equations", "-id", "m", "-version", "9")
	if got := x.do("model project", "-id", "m")["theory"].(object); len(got["edges"].([]any)) != 3 {
		t.Fatal(got)
	}
	x.refuse("", "model project", "-id", "m", "-version", "first")
	if got := x.do("model match", "-id", "m", "-version", "1", "-equation", "resp", "-run", id); got["state"] == nil {
		t.Fatal(got)
	}
	x.refuse("", "model match", "-id", "m", "-equation", "resp", "-run", "../none")
	x.do("model links", "-id", "m")
	x.refuse("", "model links", "-id", "m", "-in", x.file(object{"base_version": 2, "kind": "run", "elements": []string{"none"}, "ref": at, "equation": "resp"}))

	worth := x.do("model construct", "-in", x.file(object{"id": "worth", "name": "worth"}))["ref"]
	order := object{"kind": "fork_order", "edge": "speed-resp", "mediators": []object{nodes[2], {"id": "worth", "construct": worth}}, "keep_direct": true}
	x.do("model create", "-in", x.file(object{"id": "n", "nodes": nodes[:2], "edges": []object{{"id": "speed-resp", "from": "speed", "to": "resp", "expected": "+"}}}))
	shown = x.do("model preview", "-id", "n", "-in", x.file(object{"base_version": 1, "op": order}))
	x.do("model apply", "-id", "n", "-in", x.file(object{"base_version": 1, "op": order, "preview_sha256": shown["preview_sha256"], "reason": "次序未定"}))
	if got := first(x, x.do("model fork"), "forks"); len(got["judgments"].([]any)) != 3 {
		t.Fatal(got)
	}
	x.refuse("", "model fork", "-in", x.file(object{"id": "none", "base_version": 1, "branch": "a", "order_basis": "undetermined", "reason": "x"}))

	draft := object{"id": "x", "model": now["ref"], "edges": []string{"speed-resp"}, "judgment_rule": object{"text": "快速组更高才算成立", "test": "两组比较"}, "measures": measures}
	x.do("experiment draft", "-in", x.file(draft))
	x.refuse("", "experiment draft", "-in", x.file(with(draft, object{"id": "y", "judgment_rule": object{"text": "", "test": ""}})))
	x.do("experiment sample", "-id", "x", "-n", "312", "-base", "1", "-reason", "按预算")
	x.refuse("版本", "experiment sample", "-id", "x", "-n", "400", "-base", "1", "-reason", "按预算")
	if got := first(x, x.do("experiment show", "-id", "x"), "experiments")["experiment"].(object)["sample"].(object); got["n"] != 312.0 {
		t.Fatal(got)
	}
	for version, n := range map[string]any{"1": nil, "2": 312.0} {
		got := first(x, x.do("experiment show", "-id", "x", "-version", version), "experiments")
		if got["ref"].(object)["version"] != map[string]any{"1": 1.0, "2": 2.0}[version] || got["experiment"].(object)["sample"].(object)["n"] != n {
			t.Fatal(version, got)
		}
	}
	x.refuse("", "experiment show", "-id", "x", "-version", "3")
	x.refuse("", "experiment show", "-id", "none")
	if got := x.do("library impact", "-kind", "claim", "-id", "c", "-version", "1"); got["ref"].(object)["version"] != 1.0 {
		t.Fatal(got)
	}
	x.refuse("", "library impact", "-kind", "claim", "-id", "c", "-version", "9")
	if got := first(x, x.do("library status", "-id", "a", "-version", "1"), "sources"); got["ref"].(object)["version"] != 1.0 {
		t.Fatal(got)
	}
	x.refuse("", "library status", "-id", "a", "-version", "2")
	x.refuse("", "library reviews", "-id", "x")

	if got := x.do("library impact", "-id", "p"); got["ref"] == nil || got["uses"] == nil {
		t.Fatal(got)
	}
	x.refuse("", "library impact", "-id", "none")
	x.do("library status", "-id", "a", "-in", x.file(object{"status": "corrected", "reason": "更正", "affected": object{"passages": []any{passage}}}))
	x.refuse("status", "library status", "-id", "a", "-in", x.file(object{"status": "lost", "reason": "x", "affected": "all"}))
	// The whole of a source is about the version that was looked at.
	all := x.file(object{"status": "corrected", "reason": "整篇更正", "affected": "all"})
	x.refuse("target", "library status", "-id", "a", "-in", all)
	x.refuse("", "library status", "-id", "a", "-version", "2", "-in", all)
	if got := first(x, x.do("library status"), "sources"); len(got["status"].([]any)) != 1 {
		t.Fatal(got)
	}
	x.do("library status", "-id", "a", "-version", "1", "-in", all)
	if got := first(x, x.do("library status"), "sources"); len(got["status"].([]any)) != 2 {
		t.Fatal(got)
	}
}

// A study whose write was cut off and cannot be read keeps no other study from
// being used. It is told, and its own commands fail.
func TestCommandsBesideADamagedStudy(t *testing.T) {
	x := newTerminal(t)
	x.do("start", "-question", "回覆会影响录用吗？")
	other := filepath.Join(x.work, "intents", refs.Study{ID: "other", Synthetic: true}.Dir())
	name := "i-" + strings.Repeat("0", 40) + ".json"
	x.check(os.MkdirAll(filepath.Join(other, "open"), 0700))
	x.check(os.WriteFile(filepath.Join(other, "open", name), nil, 0600))
	x.check(os.WriteFile(filepath.Join(other, name), []byte("{"), 0600))

	for _, words := range []string{"start", "idea -text 想到的一句", "library search", "experiment draft"} {
		if code, out, log := x.run(words); code != 0 || out == "" || !strings.Contains(log, "未能补完") {
			t.Errorf("%s: exit %d, out %s, log %s", words, code, out, log)
		}
	}
	for _, words := range []string{"start -question 问题", "idea", "library search"} {
		var out, log bytes.Buffer
		if code := run(append(strings.Fields(words), "-runs", x.runs, "-workspace", x.work, "-study", "other", "-synthetic"), &out, &log); code == 0 || out.Len() > 0 {
			t.Errorf("%s: exit %d, out %s", words, code, out.String())
		}
	}
}

// A file that names another study than the command is not about this one, and
// nothing is kept of a request that is refused.
func TestCommandNamesAnotherStudy(t *testing.T) {
	x := newTerminal(t)
	x.do("start", "-question", "合成问题")
	article := filepath.Join(t.TempDir(), "a.txt")
	x.check(os.WriteFile(article, []byte("合成原文。"), 0600))
	about := object{"id": "a", "title": "合成文章", "edition": "published"}
	files := func() string {
		all := []string{}
		x.check(filepath.WalkDir(x.work, func(file string, d os.DirEntry, e error) error {
			if e == nil && !d.IsDir() {
				all = append(all, file)
			}
			return e
		}))
		return strings.Join(all, "\n")
	}
	before := files()
	real := object{"id": synthetic.ID, "synthetic": false}
	for _, study := range []any{real, object{"id": "other", "synthetic": true}, object{"id": synthetic.ID}, object{"id": synthetic.ID, "synthetic": nil}, nil, synthetic.ID} {
		in := x.file(with(about, object{"study": study}))
		for _, words := range []string{"library import -file " + article, "library passages", "library claims", "library search", "library status -id a", "library adopt -id a", "start", "start files", "idea", "model create", "model construct", "model apply -id m", "model preview -id m", "model links -id m", "experiment draft", "suggestion adopt -id s", "suggestion preview -id s"} {
			x.refuse("研究", words, "-in", in)
		}
	}
	// The same words with the flags of the real study.
	var out, log bytes.Buffer
	if code := run([]string{"library", "import", "-file", article, "-in", x.file(with(about, object{"study": synthetic})), "-runs", x.runs, "-workspace", x.work, "-study", synthetic.ID}, &out, &log); code == 0 {
		t.Error("written to the real study", out.String())
	}
	for _, bad := range []object{with(about, object{"title": " "}), with(about, object{"edition": "none"}), with(about, object{"by": "x"}), with(about, object{"extra": 1}),
		with(about, object{"relations": []object{{"kind": "corrects", "source": object{"study": synthetic, "kind": "source", "id": "none", "version": 1, "sha256": strings.Repeat("0", 64)}}}})} {
		x.refuse("", "library import", "-file", article, "-in", x.file(bad))
	}
	if after := files(); after != before {
		t.Fatalf("something was written:\n%s\n%s", before, after)
	}
	// What a request refers to is named in full as well.
	actual := func(words string, more ...string) (int, string) {
		out.Reset()
		code := run(append(strings.Fields(words), append(more, "-runs", x.runs, "-workspace", x.work, "-study", synthetic.ID)...), &out, io.Discard)
		return code, out.String()
	}
	if code, _ := actual("start", "-question", "另一项研究"); code != 0 {
		t.Fatal("no start")
	}
	_, said := actual("start")
	var began object
	x.check(json.Unmarshal([]byte(said), &began))
	anchor := first(x, began, "objects")["ref"].(object)
	for _, c := range []struct {
		study object
		code  int
	}{{object{"id": synthetic.ID}, 2}, {real, 0}} {
		if code, out := actual("idea", "-in", x.file(object{"text": "想到的一句", "anchor": with(anchor, object{"study": c.study})})); code != c.code {
			t.Error(c.study, code, out)
		}
	}
	x.do("library import", "-file", article, "-in", x.file(with(about, object{"study": synthetic})))
}

// What an assistant suggests is decided on by the researcher.
func TestSuggestionCommands(t *testing.T) {
	x := newTerminal(t)
	article := filepath.Join(t.TempDir(), "a.txt")
	x.check(os.WriteFile(article, []byte("回覆越慢，拥有感越低。"), 0600))
	source := x.do("library import", "-file", article, "-in", x.file(object{"id": "a", "title": "合成文章", "edition": "published"}))["ref"]
	passage := x.do("library passages", "-in", x.file(object{"id": "p", "source": source, "loc": object{"page": 1, "paragraph": 1}, "quote": "回覆越慢", "span": []int{0, 4}}))["ref"]
	content, e := json.Marshal(object{"passages": []object{}, "claims": []object{{"text": "助手摘出的主张", "relation": "association", "scope": object{"design": "survey"}, "strength": "weak", "measurable": "pending",
		"passages": []object{{"passage": passage, "role": "support"}}, "statistics": []object{}}}})
	x.check(e)
	ids := []string{}
	_, e = onBench(x.runs, x.work, io.Discard, func(b *serve.Bench) (any, error) {
		for _, request := range []string{"s-1", "s-2"} {
			o, e := b.Suggestions.Submit(synthetic, refs.Assistant("job-1", "main"), suggest.Submission{RequestID: request, Tool: "extract_claims", Kind: "claim", Content: content})
			if e != nil {
				return nil, e
			}
			ids = append(ids, o.Ref.ID)
		}
		return nil, nil
	})
	x.check(e)
	if got := x.do("suggestion list"); len(got["suggestions"].([]any)) != 2 {
		t.Fatal(got)
	}
	choice := object{"selection": object{"claims": []int{0}}}
	look := func(id string) (object, any) {
		shown := x.do("suggestion preview", "-id", id, "-in", x.file(choice))
		return shown, shown["suggestion"].(object)["sha256"]
	}
	shown, sha := look(ids[0])
	x.refuse("", "suggestion preview", "-id", "none", "-in", x.in)
	adopt := with(choice, object{"suggestion_sha256": sha, "preview_sha256": shown["preview_sha256"], "reason": "看过原文"})
	x.refuse("预览", "suggestion adopt", "-id", ids[0], "-in", x.file(with(adopt, object{"preview_sha256": strings.Repeat("0", 64)})))
	x.do("suggestion adopt", "-id", ids[0], "-in", x.file(adopt))
	_, sha = look(ids[1])
	x.refuse("", "suggestion reject", "-id", ids[1], "-in", x.file(object{"suggestion_sha256": strings.Repeat("0", 64), "reason": "重复"}))
	x.do("suggestion reject", "-id", ids[1], "-in", x.file(object{"suggestion_sha256": sha, "reason": "重复"}))
	if got := x.do("library claims"); len(got["claims"].([]any)) != 1 {
		t.Fatal(got)
	}
}

// A command prints no result that nobody wrote down. What it did is done, and the
// same command says so once the log can be written again.
func TestCommandsQuoteResult(t *testing.T) {
	x := newTerminal(t)
	line, code, e := baseline.Run("../../examples/p10-literature/full.manifest.json", x.runs)
	if e != nil || code != 0 {
		t.Fatal(line, e)
	}
	c, e := lineage.Open(filepath.Join(x.runs, strings.Fields(line)[1])).Coefficient()
	x.check(e)
	n, e := strconv.ParseFloat(c.Estimate, 64)
	x.check(e)
	said := strconv.FormatFloat(n, 'f', 4, 64)
	article := filepath.Join(t.TempDir(), "a.txt")
	x.check(os.WriteFile(article, []byte("回覆越慢，拥有感越低。"), 0600))
	source := x.do("library import", "-file", article, "-in", x.file(object{"id": "a", "title": "合成文章", "edition": "published"}))["ref"]
	passage := x.do("library passages", "-in", x.file(object{"id": "p", "source": source, "loc": object{"page": 1, "paragraph": 1}, "quote": "回覆越慢", "span": []int{0, 4}}))["ref"]
	content, e := json.Marshal(object{"passages": []object{}, "claims": []object{{"text": "系数约为 " + said, "relation": "association", "scope": object{"design": "survey"}, "strength": "weak", "measurable": "pending",
		"passages": []object{{"passage": passage, "role": "support"}}, "statistics": []object{}}}})
	x.check(e)
	var id string
	_, e = onBench(x.runs, x.work, io.Discard, func(b *serve.Bench) (any, error) {
		o, e := b.Suggestions.Submit(synthetic, refs.Assistant("job-1", "main"), suggest.Submission{RequestID: "s-1", Tool: "extract_claims", Kind: "claim", Content: content})
		id = o.Ref.ID
		return nil, e
	})
	x.check(e)
	choice := object{"selection": object{"claims": []int{0}}}
	shown := x.do("suggestion preview", "-id", id, "-in", x.file(choice))
	adopt := with(choice, object{"request_id": "adopt", "suggestion_sha256": shown["suggestion"].(object)["sha256"], "preview_sha256": shown["preview_sha256"], "reason": "看过原文"})

	nodes := []object{}
	for _, name := range []string{"speed", "resp"} {
		nodes = append(nodes, object{"id": name, "construct": x.do("model construct", "-in", x.file(object{"id": name, "name": name}))["ref"]})
	}
	x.do("model create", "-in", x.file(object{"id": "m", "nodes": nodes, "edges": []object{{"id": "speed-resp", "from": "speed", "to": "resp", "expected": "+", "rationale": "系数约为 " + said}}}))

	kept := filepath.Join(x.work, "sessions", synthetic.Dir())
	x.check(os.RemoveAll(kept))
	x.check(os.MkdirAll(filepath.Join(kept, "activity.jsonl"), 0700))
	quiet := func(words string, more ...string) {
		t.Helper()
		code, out, log := x.run(words, more...)
		if code == 0 || out != "" || strings.Contains(log, said) || !strings.Contains(log, "活动日志写不进") {
			t.Errorf("%s: exit %d %s %s", words, code, out, log)
		}
	}
	quiet("suggestion preview", "-id", id, "-in", x.file(choice))
	for range 2 {
		quiet("suggestion adopt", "-id", id, "-in", x.file(adopt))
	}
	quiet("suggestion list")
	quiet("library claims")
	quiet("model show", "-id", "m")
	x.check(os.RemoveAll(kept))
	x.do("suggestion adopt", "-id", id, "-in", x.file(adopt))
	x.do("model show", "-id", "m")
	claims := x.do("library claims")["claims"].([]any)
	if len(claims) != 1 || claims[0].(object)["ref"].(object)["version"] != 1.0 {
		t.Fatal(claims)
	}
	seen, e := (&session.Store{Workspace: x.work, Study: synthetic}).Events()
	x.check(e)
	if !slices.ContainsFunc(seen, func(v session.Event) bool { return v.Type == session.ResultShown }) {
		t.Fatal("nobody wrote down that it was shown")
	}
}

// The older commands print what somebody wrote about a study as well.
func TestOlderCommandsQuoteResult(t *testing.T) {
	t.Parallel()
	f := taskSetup(t)
	c, e := lineage.Open(filepath.Join(f.runs, f.base)).Coefficient()
	require(t, e)
	n, e := strconv.ParseFloat(c.Estimate, 64)
	require(t, e)
	said := strconv.FormatFloat(n, 'f', 4, 64)
	f.qualify(t)
	plain, asks := f.create(t, f.input("plain", "看看这些评论")), f.create(t, f.input("asks", "为什么系数是 "+said))
	p := f.write(t, "p.json", branch.Input{Base: branch.Base{Run: f.base}, RequestID: "quoting", Scope: "batch", Changes: []branch.Change{{Lever: "dedupe", Old: "text", New: "all"}}, Label: "batch", Purpose: "test", Reason: "系数约为 " + said, CreatedBy: "tester"})
	propose := []string{"branch", "propose", "-in", p}
	show, list := []string{"task", "show", "-task", asks}, []string{"task", "list"}
	kept := filepath.Join(f.work, "sessions", archived.Dir())
	require(t, os.RemoveAll(kept))
	require(t, os.MkdirAll(filepath.Join(kept, "activity.jsonl"), 0700))
	run := func(args []string) (string, string, error) {
		var out, log bytes.Buffer
		c := f.command(args...)
		c.Stdout, c.Stderr = &out, &log
		e := c.Run()
		return out.String(), log.String(), e
	}
	if out, log, e := run([]string{"task", "show", "-task", plain}); e != nil || !strings.Contains(out, plain) {
		t.Fatal("a task that quotes nothing: ", out, log, e)
	}
	// What was asked for is kept, and the same request gives it later.
	for _, args := range [][]string{propose, propose, show, list} {
		if out, log, e := run(args); e == nil || out != "" || strings.Contains(log, said) || !strings.Contains(log, "活动日志写不进") {
			t.Errorf("%s: %v %s %s", args[:2], e, out, log)
		}
	}
	require(t, os.RemoveAll(kept))
	for _, args := range [][]string{propose, show, list} {
		require(t, os.RemoveAll(kept))
		if out, log, e := run(args); e != nil || !strings.Contains(out, said) {
			t.Fatal(args[:2], out, log, e)
		}
		seen, e := (&session.Store{Workspace: f.work, Study: archived}).Events()
		require(t, e)
		if !slices.ContainsFunc(seen, func(v session.Event) bool { return v.Type == session.ResultShown }) {
			t.Fatal("nobody wrote down what this showed: ", args[:2])
		}
	}
	// The task does not say the kind, but the run that it began from does. So nothing
	// of the real study with this id was shown, though its estimate is the same.
	baselinetest.Twin(t, f.runs)
	forget := func(raw []byte) []byte {
		early := bytes.Replace(raw, []byte(`"synthetic":true,`), nil, 1)
		if bytes.Equal(early, raw) {
			t.Fatal(string(raw))
		}
		return early
	}
	file, log := filepath.Join(f.work, "tasks", asks, "task.json"), filepath.Join(f.work, "events.jsonl")
	raw, e := os.ReadFile(file)
	require(t, e)
	require(t, os.WriteFile(file, forget(raw), 0600))
	raw, e = os.ReadFile(log) // or it would be written again from there
	require(t, e)
	lines := bytes.SplitAfter(raw, []byte("\n"))
	for i, line := range lines {
		if bytes.Contains(line, []byte(`"type":"task"`)) && bytes.Contains(line, []byte(asks)) {
			lines[i] = forget(line)
		}
	}
	require(t, os.WriteFile(log, bytes.Join(lines, nil), 0600))
	theirs := refs.Study{ID: archived.ID}
	for _, args := range [][]string{show, list, {"task", "stop", "-task", asks}} {
		require(t, os.RemoveAll(filepath.Join(f.work, "sessions")))
		if out, log, e := run(args); e != nil || !strings.Contains(out, said) {
			t.Fatal(args, out, log, e)
		}
		for _, study := range []refs.Study{archived, theirs} {
			seen, e := (&session.Store{Workspace: f.work, Study: study}).Events()
			if e != nil && !errors.Is(e, os.ErrNotExist) {
				t.Fatal(e)
			}
			if slices.ContainsFunc(seen, func(v session.Event) bool { return v.Type == session.ResultShown }) != study.Synthetic {
				t.Error(args[:2], study, seen)
			}
		}
	}
	if raw, e = os.ReadFile(file); e != nil || bytes.Contains(raw, []byte(`"synthetic"`)) {
		t.Fatalf("%s %v", raw, e)
	}
}

// script puts a database there that loses one answer, and may tell later what it was.
func (x *terminal) script(lookup bool) {
	x.Helper()
	x.check(os.Mkdir(filepath.Join(x.work, "library-scripts"), 0700))
	x.check(os.WriteFile(filepath.Join(x.work, "library-scripts", "one.json"), fmt.Appendf(nil, `{"schema":"ariadne.library-script/v1","about":{"id":"one","disciplines":["psychology"],"lookup":%t,"price":3},"answers":{"reply speed":{"hits":[{"title":"合成文章","doi":"10.1/a","access":"abstract"}],"usage":{"requests":1},"provider_request_id":"p-1"},"lost":{"hits":[],"usage":{"requests":1},"provider_request_id":"p-2"}},"lose":["lost"]}`, lookup), 0600))
}

// allow lets the researcher search it.
func (x *terminal) allow() {
	x.Helper()
	d, e := branch.Open(x.runs, x.work)
	x.check(e)
	raw, e := json.Marshal(object{"study": synthetic, "run": nil, "libraries": []object{{"id": "one", "disciplines": []string{"psychology"}}}})
	x.check(e)
	x.check(policy.Publish(d.Jobs(), policy.Policy{Study: synthetic.ID, Synthetic: jobs.Synthetic, Grants: []policy.Grant{{ID: "search", Fingerprint: policy.Local(), Action: "search_library",
		Object: policy.Object{Study: synthetic.ID, Synthetic: jobs.Synthetic, Runless: raw}, ExpiresAt: time.Now().Add(time.Hour)}}}, true, 0))
	x.check(budget.Publish(d.Jobs(), budget.Config{Prices: map[string]int64{"local/search_library": 3}}, true, 0))
	d.Close()
}

// Why somebody closed a search is printed with it, and may quote a result.
func TestJobCommandsQuoteResult(t *testing.T) {
	x := newTerminal(t)
	line, code, e := baseline.Run("../../examples/p10-literature/full.manifest.json", x.runs)
	if e != nil || code != 0 {
		t.Fatal(line, e)
	}
	c, e := lineage.Open(filepath.Join(x.runs, strings.Fields(line)[1])).Coefficient()
	x.check(e)
	n, e := strconv.ParseFloat(c.Estimate, 64)
	x.check(e)
	said := strconv.FormatFloat(n, 'f', 4, 64)
	x.script(false)
	x.allow()
	x.do("library search", "-in", x.file(object{"request_id": "lost", "library": "one", "discipline": "psychology", "query": "lost", "filters": object{}}))
	job := func(op string, more ...string) (int, string, string) {
		var out, log bytes.Buffer
		code := run(append([]string{"job", op, "-job", jobs.ID("lost"), "-workspace", x.work, "-runs", x.runs}, more...), &out, &log)
		return code, out.String(), log.String()
	}
	kept := filepath.Join(x.work, "sessions", synthetic.Dir())
	x.check(os.RemoveAll(kept))
	x.check(os.MkdirAll(filepath.Join(kept, "activity.jsonl"), 0700))
	reason := x.file(object{"outcome": "succeeded", "provider_id": "p-2", "usage": 3, "confirm_usage": true, "reason": "对过账单，系数约为 " + said})
	for _, words := range [][]string{{"resolve", "-in", reason}, {"show"}} {
		if code, out, log := job(words[0], words[1:]...); code == 0 || out != "" || strings.Contains(log, said) || !strings.Contains(log, "活动日志写不进") {
			t.Errorf("job %s: exit %d %s %s", words[0], code, out, log)
		}
	}
	x.check(os.RemoveAll(kept))
	if code, out, log := job("show"); code != 0 || !strings.Contains(out, said) || !strings.Contains(out, `"cost":3`) {
		t.Fatal(code, out, log)
	}
	seen, e := (&session.Store{Workspace: x.work, Study: synthetic}).Events()
	x.check(e)
	if !slices.ContainsFunc(seen, func(v session.Event) bool { return v.Type == session.ResultShown }) {
		t.Fatal("nobody wrote down that it was shown")
	}
}

func TestSearchCommand(t *testing.T) {
	x := newTerminal(t)
	x.script(true)
	ask := func(id string) string {
		return x.file(object{"request_id": id, "library": "one", "discipline": "psychology", "query": "reply speed", "filters": object{}})
	}
	x.refuse("", "library search", "-in", ask("early"))
	x.allow()
	x.do("library search", "-in", ask("first"))

	// The answer is lost. The same command again finds out what became of it.
	x.file(object{"request_id": "second", "library": "one", "discipline": "psychology", "query": "lost", "filters": object{}})
	for _, want := range []string{"unverified", "finished", "finished"} {
		code, out, log := x.run("library search", "-in", x.in)
		var got object
		if e := json.Unmarshal([]byte(out), &got); code != 0 || e != nil || got["state"] != want {
			t.Fatalf("want %s: exit %d %s %s", want, code, out, log)
		}
	}
	if got := x.do("library search"); len(got["searches"].([]any)) != 2 {
		t.Fatal(got)
	}
}

func TestStudyCommandUsage(t *testing.T) {
	for _, args := range [][]string{{"library"}, {"library", "none"}, {"model", "-id", "m"}, {"start"}, {"idea", "-runs", "a", "-workspace", "b", "more"}, {"experiment", "show", "-none"}} {
		var out, log bytes.Buffer
		if code := run(args, &out, &log); code != 2 || out.Len() != 0 || log.Len() == 0 {
			t.Errorf("%v: %d %s %s", args, code, &out, &log)
		}
	}
	// Every command of the list is there.
	for group, names := range map[string]string{"library": "import passages claims search status impact", "model": "show preview apply equations project match links fork",
		"experiment": "draft show sample", "suggestion": "list adopt reject"} {
		for _, name := range strings.Fields(names) {
			if studyCommands[group][name] == nil {
				t.Errorf("no command %s %s", group, name)
			}
		}
	}
}

// A contrast says so before it is printed, or it is not printed.
func TestContrastIsNoted(t *testing.T) {
	x := newTerminal(t)
	line, code, e := baseline.Run("../../examples/p02-three-maps/t01/base.manifest.json", x.runs)
	if e != nil || code != 0 {
		t.Fatal(line, e)
	}
	id := strings.Fields(line)[1]
	contrast := func(work string) (int, string, string) {
		var out, log bytes.Buffer
		code := run([]string{"contrast", "-runs", x.runs, "-workspace", work, "-base", id, "-against", id}, &out, &log)
		return code, out.String(), log.String()
	}
	if code, out, log := contrast(x.work); code != 0 || !strings.Contains(out, "estimate") {
		t.Fatal(code, out, log)
	}
	log, e := (&session.Store{Workspace: x.work, Study: archived}).Events()
	x.check(e)
	if len(log) != 2 || log[1].Surface != "command" || log[1].Shown.Run != id {
		t.Fatal(fmt.Sprintf("%+v", log))
	}
	broken := t.TempDir()
	x.check(os.MkdirAll(filepath.Join(broken, "sessions", archived.Dir(), "activity.jsonl"), 0700))
	if code, out, log := contrast(broken); code == 0 || out != "" || !strings.Contains(log, "活动日志") {
		t.Fatal(code, out, log)
	}
}

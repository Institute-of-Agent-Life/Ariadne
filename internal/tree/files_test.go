package tree

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	papers "github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// furnished makes a workspace that has each kind of file which the tree reads, and
// notes what every file said on the way.
func furnished(t *testing.T) (*desk, map[string][][]byte) {
	t.Helper()
	d := setup(t)
	said := map[string][][]byte{}
	note := func() {
		t.Helper()
		must(t, filepath.WalkDir(filepath.Dir(d.work), func(name string, at fs.DirEntry, e error) error {
			if e != nil || !at.Type().IsRegular() {
				return e
			}
			raw, e := os.ReadFile(name)
			if old := said[name]; len(old) == 0 || !bytes.Equal(old[len(old)-1], raw) {
				said[name] = append(old, raw)
			}
			return e
		}))
	}
	l, me := d.from.Library, refs.Researcher()
	start, e := l.SaveStart(t01, me, papers.StartRequest{RequestID: "s1", Kind: "phenomenon", Original: "起点的问题", Phenomenon: &papers.Observed{Scene: "页面", Falsifiers: []string{"相反的观察"}}})
	must(t, e)
	for i := range 2 {
		plan := papers.Plan{Phenomenon: start.Ref, StopWhen: "够了", Searched: []papers.RefOrText{{Text: "合成检索"}}, NextTest: papers.NextTest{What: fmt.Sprint("再看一次", i)}, Explanations: []papers.Explanation{{ID: "a", Text: fmt.Sprint("解释", i)}}}
		_, e = l.SaveDirection(t01, me, papers.DirectionRequest{Head: papers.Head{RequestID: d.id("d"), ID: "d1", BaseVersion: i}, Plan: plan})
		must(t, e)
	}
	_, e = l.SaveIdea(t01, me, papers.IdeaRequest{Head: papers.Head{RequestID: "i1", ID: "i1"}, Idea: papers.Idea{Text: "念头", Anchor: start.Ref, Kind: "note"}})
	must(t, e)
	note()
	p, q, r := d.previewed(t, d.restore(t)), d.previewed(t, d.propose(t, every)), d.propose(t, users)
	note()
	made := d.run(t, p)
	note()
	d.authorize(t, q)
	d.previewed(t, q)
	one := d.adopt(t, p, made)
	note()
	d.choose(t, made, 0)
	d.reject(t, r)
	note()
	d.withdraw(t, one)
	note()
	d.ask(t, jobs.Synthetic, "task-1", q)
	note()
	for _, a := range []Action{{Kind: Archive, Target: proposal(r).String()}, {Kind: Viewed}, {Kind: Unarchive, Target: proposal(r).String()}} {
		g, e := d.Tree.Global(t01)
		must(t, e)
		if a.RequestID = d.id("act"); a.Kind == Viewed {
			a.Snapshot = *g.SnapshotID
		}
		_, e = d.Tree.Act(t01, me, a)
		must(t, e)
		note()
	}
	x := item(t, d.see(t, t01), ToolGrant)
	_, e = d.Tree.Act(t01, me, Action{RequestID: "keep", Kind: KeepAll, Target: x.ID, SourceVersion: x.Version})
	must(t, e)
	old := branch.Adoption{Schema: "ariadne.adoption/v1", Study: t01.ID, Synthetic: true, ID: "adopt-old", Proposal: p.ID, Run: made, By: "decider", At: "2025-05-01T00:00:00Z", Status: "adopted", Reason: "旧的理由", Conflicts: []string{}}
	for _, n := range d.see(t, t01).nodes {
		if n.Key == (Key{Run, made}) {
			old.RunSHA256 = n.Evidence[0].SHA256
		}
	}
	raw, e := json.Marshal(old)
	must(t, e)
	must(t, os.WriteFile(d.work+"/adoptions/adopt-old.json", raw, 0600))
	note()
	return d, said
}

// all that the tree says of a study, and apart from it what it warns of.
func (d *desk) says(t *testing.T) (all, warned string) {
	t.Helper()
	v, e := d.Tree.Open(t01)
	if e != nil {
		return e.Error(), e.Error()
	}
	news := v.news()
	texts, e := v.Search(Query{Text: "合成"})
	must(t, e)
	sums := map[string]any{}
	for k := range v.nodes {
		x, e := v.Summary(k)
		must(t, e)
		sums[k.String()] = x
	}
	// The basis of each answer has the warnings.
	clean := regexp.MustCompile(`"(problems|sources)":\[[^\[\]]*(\[[^\[\]]*\][^\[\]]*)*\],?`)
	raw, e := json.Marshal([]any{v.Graph(), v.items, news, texts.Hits, sums})
	must(t, e)
	told, e := json.Marshal([]any{v.Problems, v.Sources})
	must(t, e)
	return clean.ReplaceAllString(string(raw), ""), string(told)
}

var names = []struct{ from, to string }{
	{`[0-9a-f]{32,}`, "<id>"}, {`\d{8}T[0-9A-Z.-]+`, "<time>"}, {`preview-[a-z2-7]{20,}`, "preview-<id>"}, {`(propose|run|decide|act|d|task)-\d+`, "$1-<n>"}, {`\bv\d+\b`, "v<n>"}, {`previews/\d+`, "previews/<n>"}, {`uses/\d+`, "uses/<n>"},
}

func kindOf(name string) string {
	for _, x := range names {
		name = regexp.MustCompile(x.from).ReplaceAllString(name, x.to)
	}
	return name
}

// bare is what the tree does not read. What it only knows by a digest needs no trial
// of each member.
var bare = regexp.MustCompile(`^runs/|/previews/<n>/|/http-previews/|/source/|^work/(active|budget|ledger|pending|policy|preview-claims|requests|selections)/|^work/jobs/[^/]*/(commitment|grant|receipt|stages|started)|dispatch.lock|/view-snapshots/`)

// lone are the statements that are on record once. If one of them is changed or lost,
// nothing else could say so.
var lone = map[string]string{"work/adoptions/adopt-old.json": "delete by reason"}

// Whatever happens to a file that the tree reads, it says the same as before or that
// something is wrong. Another answer without a warning is what nobody would notice.
func TestEveryFile(t *testing.T) {
	t.Parallel()
	d, said := furnished(t)
	before, fine := d.says(t)
	if v := d.see(t, t01); len(v.Problems) != 0 {
		t.Fatalf("%+v", v.Problems)
	}
	seen := map[string]int{}
	for _, name := range slices.Sorted(maps.Keys(said)) {
		rel, e := filepath.Rel(filepath.Dir(d.work), name)
		must(t, e)
		kind := kindOf(rel)
		if seen[kind]++; seen[kind] > 2 || seen[kind] == 2 && bare.MatchString(kind) {
			continue
		}
		whole, e := os.ReadFile(name)
		if os.IsNotExist(e) {
			continue
		}
		must(t, e)
		try := func(what, member string) {
			t.Helper()
			if now, warned := d.says(t); warned == fine && now != before {
				alone := slices.Contains(strings.Fields(lone[kind]), cmp.Or(member, what)) && what != "without" && what != "null"
				if !alone {
					t.Errorf("%s, %s %s: another answer without a warning", rel, what, member)
				}
			}
		}
		write := func(raw []byte) {
			t.Helper()
			must(t, os.WriteFile(name, raw, 0600))
		}
		must(t, os.Remove(name))
		try("delete", "")
		if old := said[name]; len(old) > 1 {
			write(old[len(old)-2])
			try("older", "")
		}
		if len(whole) > 0 {
			write(append(slices.Clone(whole[:len(whole)-1]), whole[len(whole)-1]^1))
			try("one byte", "")
		}
		for _, line := range apart(whole) {
			var m map[string]json.RawMessage
			if json.Unmarshal(line, &m) != nil || bare.MatchString(kind) {
				continue
			}
			for _, member := range slices.Sorted(maps.Keys(m)) {
				was := m[member]
				for what, put := range map[string]json.RawMessage{"without": nil, "null": []byte("null"), "changed": other(was)} {
					if m[member] = put; put == nil {
						delete(m, member)
					}
					raw, e := json.Marshal(m)
					must(t, e)
					write(bytes.Replace(whole, line, raw, 1))
					try(what, member)
					m[member] = was
				}
			}
		}
		write(whole)
	}
	if now, warned := d.says(t); now != before || warned != fine {
		t.Error("not as before")
	}
}

// apart gives the first and the last line of a log, or the whole of any other file.
func apart(whole []byte) [][]byte {
	lines := bytes.Split(bytes.TrimSuffix(whole, []byte("\n")), []byte("\n"))
	if json.Valid(whole) || len(lines) < 2 {
		return [][]byte{bytes.TrimSuffix(whole, []byte("\n"))}
	}
	return [][]byte{lines[0], lines[len(lines)-1]}
}

// other is another value of the same kind.
func other(raw json.RawMessage) json.RawMessage {
	switch raw[0] {
	case '"':
		return []byte(string(raw[:len(raw)-1]) + `x"`)
	case 't':
		return []byte("false")
	case 'f', 'n':
		return []byte("true")
	case '[':
		return []byte("[]")
	case '{':
		return []byte("{}")
	}
	if string(raw) == "0" {
		return []byte("1")
	}
	return []byte(string(raw) + "1")
}

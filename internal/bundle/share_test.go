package bundle

import (
	"bytes"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func TestDisclosure(t *testing.T) {
	t.Parallel()
	r := newRestrictions()
	for _, v := range []string{"0", "1", "王林", "PRIVATE_TEXT_672"} {
		r.add(v)
	}
	for _, doc := range []string{`{"question":"王林"}`, `{"question":"0"}`, `{"question":"1"}`, `{"other":"aPRIVATE_TEXT_672b"}`} {
		if r.inspect([]byte(doc)) == nil {
			t.Fatalf("restricted value accepted at %s", doc)
		}
	}
	t04.Must(t, r.inspect([]byte(`{"estimate":1,"se":0,"version":"1","terms":["王林"],"question":"合法 1"}`)))
	r.suppress = true
	if r.inspect([]byte(`{"table":{"n":1}}`)) == nil {
		t.Fatal("small cell n published")
	}
}

// What a person wrote is found inside other words, also if it is made of signs.
// Numbers, dates and single characters are not, and a short word of Latin letters
// only is no part of a longer one.
func TestPhrases(t *testing.T) {
	t.Parallel()
	for phrase, x := range map[string]struct{ in, out []string }{
		"待複查":        {[]string{"待複查", "何時待複查？", "待，複 查", "何時待，複查？", "x = 1 # 待複查"}, []string{"待複", "複查待"}},
		"複查":         {[]string{"何時待複查？", "a複查b"}, []string{"複核", "查複"}},
		"是":          {[]string{"是", "是。"}, []string{"是否", "不是"}},
		"是。":         {[]string{"是", "是。"}, []string{"是否", "不是。"}},
		"ok":         {[]string{"OK", "is it ok?", "ｏｋ", "run_ok", "都ok了"}, []string{"token", "look", "oklahoma"}},
		"A組":         {[]string{"看a組", "Ａ組"}, []string{"A 小組"}},
		"Some Words": {[]string{"somewords", "all some-words here"}, []string{"some other words"}},
		"12":         {[]string{"12"}, []string{"312", "12組"}},
		"2026-01":    {[]string{"2026-01", "自 2026-01 起"}, []string{"202601", "2026-1"}},
		"C++":        {[]string{"採用 C++ 嗎？", "ｃ＋＋"}, []string{"採用 C 嗎？", "C+"}},
		"C#":         {[]string{"用C#寫", "Ｃ＃", "C #"}, []string{"用 C 寫", "B#"}},
		"v1":         {[]string{"看v1組", "V 1", "v1b"}, []string{"v2", "1"}},
		"A/B":        {[]string{"做 a/b 測試", "A B", "分組A/B2"}, []string{"about", "A 或 B"}},
		"#AI":        {[]string{"追蹤#AI2026", "＃ai", "用 AI 寫"}, []string{"maid", "AI2026"}},
		"I am":       {[]string{"so i am here", "I-am"}, []string{"iambic", "Miami"}},
		"été":        {[]string{"un ÉTÉ sec", "été"}, []string{"étés", "répété"}},
		"NaN":        {[]string{"is it nan?"}, []string{"banana"}},
		"or":         {[]string{"this or that"}, []string{"for", "order"}},
		"⊕⊗":         {[]string{"加上⊕⊗之後", "⊕ ⊗"}, []string{"⊕", "⊗⊕"}},
		"？！":         {[]string{"真的？！", "?!"}, []string{"真的？", "真的！"}},
		"⊕":          {[]string{"⊕"}, []string{"加上⊕之後"}},
		"。":          {[]string{"。"}, []string{"句子。"}},
		"5%":         {[]string{"5%"}, []string{"15%", "佔 5"}},
	} {
		r := newRestrictions()
		r.say(phrase)
		check := func(field, text string) error {
			return r.check(&archive{members: map[string][]byte{"runs/run-1.json": t04.JSON(t, object{field: text})}})
		}
		for _, text := range x.in {
			verifyErr(t, check("question", text), Restricted, "text")
		}
		for _, text := range x.out {
			t04.Must(t, check("question", text))
			t04.Must(t, check("script", text))
		}
	}
	// The names of fields are ours. A word that is one stops nothing.
	r := newRestrictions()
	r.say("se")
	t04.Must(t, r.inspect([]byte(`{"se":0,"question":"seven"}`)))
}

func assertSuppressed(t *testing.T, raw []byte) {
	t.Helper()
	var x any
	t04.Must(t, json.Unmarshal(raw, &x))
	var counts []int
	var walk func(any)
	walk = func(x any) {
		switch v := x.(type) {
		case map[string]any:
			for k, y := range v {
				switch k {
				case "keys", "sample_keys_list", "names", "exits", "products", "months", "a_list", "b_list":
					t.Fatal("released list", k)
				case "n", "groups", "count", "counts", "length", "total_count":
					if n, ok := y.(float64); ok {
						counts = append(counts, int(n))
					} else {
						t.Fatal("released count", k)
					}
				}
				walk(y)
			}
		case []any:
			for _, y := range v {
				walk(y)
			}
		}
	}
	walk(x)
	// Exhaust the sums and differences of all released counts, including
	// boundary counts, without deriving the oracle from the projection.
	sums := map[int]bool{0: true}
	for _, n := range counts {
		next := map[int]bool{}
		for k := range sums {
			next[k] = true
			next[k+n] = true
			next[k-n] = true
		}
		sums = next
	}
	if sums[1] || len(counts) > 0 {
		t.Fatalf("small cell recoverable %v", counts)
	}
	for _, mark := range []string{"PRIVATE_REASON_824", "PRIVATE_ERROR_991", "PRIVATE_NOTE_207", "PRIVATE_FILE_445", "合成通报 a01", "n0008", "a01-2025-06"} {
		if bytes.Contains(raw, []byte(mark)) {
			t.Fatal("leaked marker")
		}
	}
}

func TestSourceRestrictions(t *testing.T) {
	t.Parallel()
	c := newCatalog(Study{"study", true})
	const name = "workspace/notes/study@synthetic/b/n/v1.json"
	c.files[name] = classify(name, []byte(`{"result":{"error":"PRIVATE_DIAGNOSTIC_981"}}`))
	c.files["workspace/PRIVATE_FILE_445"] = classify("workspace/PRIVATE_FILE_445", nil)
	q := Request{Profile: Share, Study: Study{"study", true}, Settings: Settings{SmallCellK: 5}}
	project := func(value string) error {
		snap := snapshot{members: map[string][]byte{}}
		q.Question = value
		return snap.share(c, nil, q)
	}
	for _, v := range []string{"PRIVATE_DIAGNOSTIC_981", "PRIVATE_FILE_445"} {
		verifyErr(t, project(v), Restricted, "text")
		t04.Must(t, project("合法 0 1"))
	}
	q.Settings.FileNames = true
	t04.Must(t, project("PRIVATE_FILE_445"))
	// A column map in a source copy is not a decision reason.
	const decl = "workspace/proposals/p/source/example.lineage.json"
	c.files[decl] = classify(decl, []byte(`{"levels":{"record":{"columns":{"reason":"reason"}}}}`))
	t04.Must(t, project("reason_code"))
}

// Every kind of record is here with what a person can type into it, which no share
// repeats. The rest are our own words, names of columns and excerpts of the data,
// and these stop nothing.
func TestTyped(t *testing.T) {
	t.Parallel()
	records := map[string]string{
		"selections/s/selection.json":           `{"schema":"ariadne.selection/v1","note":"typed note","context":{"question":"ours question"},"items":[{"record":"r","text":"ours excerpt"}]}`,
		"judgments/s/v1.json":                   `{"schema":"ariadne.judgment/v1","answers":{"same_event":{"value":"ours value","basis":"typed basis"}},"fields":["ours column"],"missing_evidence":["typed evidence"]}`,
		"proposals/p/proposal.json":             `{"schema":"ariadne.proposal/v1","scope":"ours scope","label":"typed label","purpose":"typed purpose","reason":"typed reason","base":{"label":"ours base"}}`,
		"proposals/p/source/x.lineage.json":     `{"branch":{"label":"ours label","purpose":"ours purpose"},"levels":{"record":{"columns":{"text":"ours column"}}}}`,
		"proposals/p/previews/1/preview.json":   `{"schema":"ariadne.preview/v1","error":"typed error"}`,
		"proposals/p/previews/1/x.lineage.json": `{"reason":"ours reason"}`,
		"authorizations/a/authorization.json":   `{"schema":"ariadne.authorization/v1","note":"typed note"}`,
		"authorizations/a/uses/1/reserve.json":  `{"run":"ours run"}`,
		"jobs/j/receipt.json":                   `{"outcome":"ours outcome","reason":"typed reason"}`,
		"sessions/s/pending.json":               `{"breakpoint":{"editor":{"surface":"note","fields":{"text":"typed draft"}}}}`,
		"adoptions/a.json":                      `{"schema":"ariadne.adoption/v1","reason":"typed reason","scope":"ours scope","priority":"ours priority"}`,
		"quarantine/run.json":                   `{"reason":"typed reason"}`,
		"refusals.jsonl":                        `{"reason":"typed reason"}` + "\n" + `{"error":"typed error"}`,
		"jobs/j/job.json":                       `{"schema":"ariadne.job/v1","note":"typed note","kind":"ours kind"}`,
		"tasks/t/task.json":                     `{"goal":"typed goal","fields":{"text":"ours column","key":"ours key"},"content":{"kind":"ours kind"}}`,
		"tasks/t/inputs/i.json":                 `{"text":"typed input"}`,
		"tasks/t/turns/1.json":                  `{"request":{"messages":[{"text":"typed message"}]}}`,
		"events.jsonl":                          `{"type":"started","data":{"goal":"typed goal","kind":"ours kind"}}`,
		"decisions/d.json":                      `{"schema":"ariadne.decision/v1","kind":"defer","at":"2026-01-02T03:04:05Z","reason":"typed reason","mainline":{"scope":"typed scope"},"hold":{"reopen_condition":"typed condition","impact":{"scope":"ours scope"}}}`,
		"decisions/intents/i.json":              `{"decision":{"withdraw":{"not_carried":[{"edit":{"removed":"typed cut","added":"typed addition"}}]}},"files":[{"data":{"schema":"ariadne.mainline/v1","scope":"typed scope"}}]}`,
		"sessions/s/activity.jsonl":             `{"type":"todo_added","title":"typed title"}`,
		"sessions/s/breakpoints/b/v1.json":      `{"editor":{"surface":"note","fields":{"free":"typed draft"}},"anchors":[{"record":"r","text":"ours excerpt"}]}`,
		"notes/s/b/n/v1.json":                   `{"text":"typed text","node":"ours node"}`,
		"mainline/s/v1.json":                    `{"schema":"ariadne.mainline/v1","reason":"typed reason","scope":"typed scope","branch":"ours branch"}`,
		"discussion-releases/r.json":            `{"text":"typed reply","task_id":"ours task"}`,
		"trials/k/sessions/s/end.json":          `{"retell":{"basis":"typed basis","free":"typed answer"},"answers":{"record":"ours record"}}`,
		"trials/k/decisions/d.json":             `{"reason":"typed reason","failing_step":"typed step","hypothesis_outcome":"typed hypothesis","tool_outcome":"typed tool"}`,
		"trials/k/revisions/r/v1.json":          `{"decision_ref":"ours decision","original":"typed original","change":"typed change","conditions":"typed conditions","affected":"typed part","acceptance":"typed test","exception":"typed exception"}`,
		"policy/reviews/r.json":                 `{"reason":"typed reason","autonomy":"ours autonomy"}`,
		"egress/t/i.json":                       `{"reason":"typed reason","kind":"ours kind"}`,
		"drafts/d/v1.json":                      `{"draft_id":"ours draft","content":{"rule":"typed rule","free":["typed item"]}}`,
		"takeovers/t.back.json":                 `{"by":"ours name","changes":["typed change"],"exceptions":["typed exception"],"open":["typed question"],"next":["typed step"]}`,
	}
	bare := []Class{Archive, Receipt, Control, Registration, Ledger, Sweep, Pending, Comparison, Budget}
	for _, kind := range sources {
		if !slices.Contains(bare, kind.class) && kind.via != "busy" && !slices.ContainsFunc(slices.Collect(maps.Keys(records)), func(p string) bool { return kind.pattern.MatchString("workspace/" + p) }) {
			t.Error("nobody says what is typed into", kind.pattern)
		}
	}
	words := regexp.MustCompile(`"(typed|ours) [a-z]+"`)
	for p, record := range records {
		c := newCatalog(Study{"study", true})
		c.files["workspace/"+p] = classify("workspace/"+p, []byte(record))
		if len(words.FindAllString(record, -1)) == 0 {
			t.Error("no words in", p)
		}
		for _, w := range words.FindAllString(record, -1) {
			snap := snapshot{members: map[string][]byte{}}
			e := snap.share(c, nil, Request{Profile: Share, Study: c.study, Settings: Settings{SmallCellK: 5, FileNames: true}, Question: "about " + w[1:len(w)-1]})
			if stopped := e != nil; stopped != (w[1] == 't') {
				t.Errorf("%s in %s: %v", w, p, e)
			}
		}
	}
}

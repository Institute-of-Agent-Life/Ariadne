package measure

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// tabled is a study with one export and one leak check.
func tabled(t *testing.T) (l *lab, m refs.Ref, x *Exported, leak refs.Ref, q LeakRequest, found LeakCheck) {
	t.Helper()
	l = fresh(t)
	m = l.measure("tone", 0, l.eight(t).spec)
	x, err := l.Export(study, me, ExportRequest{l.next(), m})
	must(t, err)
	q = l.predicted(t)
	leak, found = l.leaks(q)
	return
}

// Every file that a run can be given is listed with what it was made of, and no lock is
// taken for it.
func TestS01_R18_08_Tables(t *testing.T) {
	t.Parallel()
	l, m, x, leak, q, found := tabled(t)
	var got []Table
	must(t, l.Journal.Read(study, refs.Everything(), func(*refs.View) (err error) {
		got, err = l.Tables(study)
		return err
	}))
	equal(t, got, []Table{{x.CSVSHA256, m, CSV}, {x.NoteSHA256, m, Note}, {x.BareSHA256, m, Bare}, {found.BeforeSHA256, leak, Before}, {found.AfterSHA256, leak, After}})
	none, err := l.Tables(refs.Study{ID: study.ID})
	must(t, err)
	equal(t, none, []Table{})
	_, err = l.Tables(refs.Study{ID: "../p11"})
	is(t, err, refs.ErrInvalid)

	of, err := l.Datasets(m)
	must(t, err)
	equal(t, of, []refs.Ref{l.measurementOf(m).Dataset})
	of, err = l.Datasets(leak)
	must(t, err)
	equal(t, of, []refs.Ref{q.Prediction.Dataset, q.Target.Dataset, q.Train, q.Features[0].Dataset, q.Features[1].Dataset})
	o, err := l.Coding.SaveSet(study, me, coding.SetRequest{Head: l.head("", 0), Role: coding.Dev, AcceptBurn: true, Dataset: q.Prediction.Dataset, Selection: coding.Selection{Purposive: l.items(q.Prediction.Dataset, "stable")}})
	must(t, err)
	v, err := l.Coding.OpenSet(study, me, coding.Named{RequestID: l.next(), Set: o.Ref.ID, SetSHA256: o.Ref.SHA256})
	must(t, err)
	q.RequestID, q.Train = l.next(), v.Ref
	leak, _ = l.leaks(q)
	of, err = l.Datasets(leak)
	must(t, err)
	equal(t, of[2], q.Prediction.Dataset)
	other := leak
	other.SHA256 = m.SHA256
	_, err = l.Datasets(other)
	is(t, err, refs.ErrDigest)
	_, err = l.Datasets(q.Train)
	is(t, err, refs.ErrKind)
	set := fmt.Sprintf("coding/%s/sets/%s/v%d.json", study.Dir(), q.Train.ID, q.Train.Version)
	l.damage(set, func(s string) string { return s + " " })
	_, err = l.Datasets(leak)
	is(t, err, refs.ErrDigest)
}

// Whatever is lost or changed is refused with the name of the line or of the check, and
// what is sound is given all the same.
func TestS01_R18_08_TablesUnread(t *testing.T) {
	t.Parallel()
	l, m, _, leak, _, _ := tabled(t)
	_, err := l.Export(study, me, ExportRequest{l.next(), l.measure("tone", 1, l.measurementOf(m))})
	must(t, err)
	dir := study.Dir()
	exports, listed, check := "measure-exports/"+dir+"/exports.jsonl", "measure-logs/"+dir+"/measures.jsonl", "leakchecks/"+dir+"/"+leak.ID+".json"
	lines := strings.Count(string(l.raw(t, listed)), "\n")
	second := func(old, new string) func(string) string {
		return func(s string) string {
			i := strings.Index(s, "\n") + 1
			return s[:i] + strings.Replace(s[i:], old, new, 1)
		}
	}
	for name, c := range map[string]struct {
		file string
		as   func(string) string
		what string
		line int
		left int
	}{
		"a line that is no record":   {exports, second("{", "["), "测量导出记录", 2, 5},
		"a line out of its place":    {exports, second(`"seq":2`, `"seq":3`), "测量导出记录", 2, 5},
		"a line of another study":    {exports, second(`"synthetic":true`, `"synthetic":false`), "测量导出记录", 2, 5},
		"a line without its digest":  {exports, second(`"csv_sha256":"`, `"csv_sha256":"0`), "测量导出记录", 2, 5},
		"a part of a line is left":   {exports, func(s string) string { return s + `{"seq":3,"measu` }, "测量导出记录", 3, 8},
		"the last line is gone":      {exports, lastLine, "测量导出记录", 2, 5},
		"all lines are gone":         {exports, func(string) string { return "" }, "测量导出记录", 1, 2},
		"another number in a line":   {exports, second(`"rows":`, `"rows":1`), "测量导出记录", 0, 8},
		"the last one is not listed": {listed, lastLine, "测量清单", lines, 8},
		"the check is another":       {check, func(s string) string { return s + " " }, "泄题检查 " + leak.ID, 0, 6},
	} {
		t.Run(name, func(t *testing.T) {
			c, l := c, l.copied(t)
			l.damage(c.file, c.as)
			got, err := l.Tables(study)
			var at *Unread
			if !errors.As(err, &at) || at.Study != study || at.What != c.what || at.Line != c.line || len(got) != c.left {
				t.Fatalf("%v, %d left", err, len(got))
			}
			if c.line > 0 && !strings.Contains(err.Error(), "第 ") {
				t.Error(err)
			}
		})
	}
	c := l.copied(t)
	must(t, os.Remove(filepath.Join(c.dir, check)))
	_, err = c.Tables(study)
	is(t, err, refs.ErrDamaged)
	c = l.copied(t)
	must(t, os.RemoveAll(filepath.Join(c.dir, "measure-log-ends", dir, "measure_export")))
	_, err = c.Tables(study)
	is(t, err, refs.ErrDamaged)

	// The very first line was never finished, and nothing says that there was one.
	c = l.copied(t)
	c.damage(exports, func(s string) string { return s[:20] })
	must(t, os.RemoveAll(filepath.Join(c.dir, "measure-log-ends", dir, "measure_export")))
	_, err = c.Tables(study)
	var at *Unread
	if !errors.As(err, &at) || at.What != "测量导出记录" || at.Line != 1 {
		t.Error(err)
	}
}

func (l *lab) raw(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(l.dir, name))
	must(t, err)
	return b
}

// An export that is decided and only half there is not passed over.
func TestS01_R18_08_TablesBusy(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	m := l.measure("tone", 0, l.eight(t).spec)
	func() {
		defer func() { recover(); l.Journal.Fault = nil }()
		l.Journal.Fault = func(at string) {
			if at == "committed" {
				panic(at)
			}
		}
		l.Export(study, me, ExportRequest{"half", m})
	}()
	_, err := l.Tables(study)
	is(t, err, refs.ErrBusy)
	must(t, l.Journal.Recover())
	got, err := l.Tables(study)
	must(t, err)
	if !slices.ContainsFunc(got, func(x Table) bool { return x.Of == m }) {
		t.Error(got)
	}
}

// What does not hold together may still name a file, and then it says where. What is
// sound beside it is not searched.
func TestS01_R18_08_Mention(t *testing.T) {
	t.Parallel()
	l, _, x, leak, _, found := tabled(t)
	exports, check := "measure-exports/"+study.Dir()+"/exports.jsonl", "leakchecks/"+study.Dir()+"/"+leak.ID+".json"
	all := []string{x.CSVSHA256, x.NoteSHA256, x.BareSHA256, found.BeforeSHA256, found.AfterSHA256}
	for _, sha := range all {
		must(t, l.Mention(study, sha)) // everything holds together
	}
	l.damage(exports, func(s string) string { return strings.Replace(s, `"bare_sha256":`, `"bare_sha256": `, 1) })
	for _, sha := range all[2:] {
		must(t, l.Mention(study, sha)) // only numbers, or in a check that is sound
	}
	l.damage(check, func(s string) string { return s + " " })
	var at *Unread
	for sha, want := range map[string]Unread{
		x.CSVSHA256:        {What: "测量导出记录", Line: 1},
		x.NoteSHA256:       {What: "测量导出记录", Line: 1},
		found.BeforeSHA256: {What: "泄题检查 " + leak.ID},
		found.AfterSHA256:  {What: "泄题检查 " + leak.ID},
	} {
		err := l.Mention(study, sha)
		if !errors.As(err, &at) || at.Study != study || at.What != want.What || at.Line != want.Line || !errors.Is(err, refs.ErrDamaged) {
			t.Error(want, err)
		}
	}
	must(t, l.Mention(study, x.BareSHA256))
	must(t, l.Mention(study, strings.Repeat("0", 64)))
	must(t, l.Mention(refs.Study{ID: "p99"}, x.CSVSHA256))
	is(t, l.Mention(study, "0"), refs.ErrInvalid)
	is(t, l.Mention(refs.Study{ID: "../p11"}, x.CSVSHA256), refs.ErrInvalid)

	// Whatever is left of a study is enough to find it.
	for _, left := range []string{"measure-exports", "leakchecks"} {
		c := l.copied(t)
		for _, dir := range []string{"measures", "measure-logs", "measure-log-ends", "measure-exports", "leakchecks"} {
			if dir != left {
				must(t, os.RemoveAll(filepath.Join(c.dir, dir)))
			}
		}
		if list, err := c.Studies(); err != nil || !slices.Contains(list, study) {
			t.Error(left, list, err)
		}
	}
}

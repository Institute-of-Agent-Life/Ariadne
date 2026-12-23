package verify

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestSealReadsOnce(t *testing.T) {
	l := fresh(t)
	s := l.source("data", "u2 u1 u2", 5)
	l.data["data"]["notes/readme.txt"] = "no \"table\nat all"
	d := l.domain("units", s)
	q := SealRequest{RequestID: "seal", Source: s, Domain: &d}
	_, err := l.Seal(study, bot, q)
	is(t, err, refs.ErrIdentity)
	x, err := l.Seal(study, me, q)
	must(t, err)
	l.data["data"]["input.csv"] = table("u9", 9)
	again, err := l.Seal(study, me, q)
	must(t, err)
	equal(t, again, x)
	if l.opened != 1 {
		t.Fatal("read", l.opened, "times")
	}
	if x.Snapshot.Token == "" || x.Snapshot.SHA256 != "" || x.Source.Token == "" || x.Source.SHA256 != "" {
		t.Fatal(text(t, x))
	}
	dir := sealedDir(study, x.Snapshot.ID)
	if got := l.files(dir + "/files"); got[dir+"/files/input.csv"] != table("u2 u1 u2", 5) || got[dir+"/files/notes/readme.txt"] != "no \"table\nat all" {
		t.Fatal(got)
	}
	i, err := l.root().Stat(dir + "/files/input.csv")
	must(t, err)
	if i.Mode().Perm() != 0600 {
		t.Fatal(i.Mode())
	}
	must(t, l.read(study, func(o *op) error {
		i, y, err := o.index(l.refOf(o, x))
		if err == nil && (len(i.Keys) != 2 || i.Keys[0] != "u1" || !i.Complete || len(y.Files) != 2) {
			t.Error(text(t, i))
		}
		return err
	}))
	if strings.Contains(text(t, x), "rows") {
		t.Fatal("the size of the data is shown")
	}
}

func (l *lab) refOf(o *op, x PublicSnapshot) refs.Ref {
	v, err := o.Version("snapshot", x.Snapshot.ID, 0)
	must(l.t, err)
	return v.Ref
}

func TestSealNeedsKeys(t *testing.T) {
	l := fresh(t)
	s := l.source("data", "u1 u2", 5)
	d := l.domain("units", s)
	_, err := l.Seal(study, me, SealRequest{RequestID: l.id(), Source: s})
	is(t, err, refs.ErrInvalid)
	_, err = l.Seal(study, me, SealRequest{RequestID: l.id(), Source: s, Domain: &d, Columns: []string{"y"}})
	is(t, err, refs.ErrInvalid)
	missing := s
	missing.ID = "nowhere"
	_, err = l.Seal(study, me, SealRequest{RequestID: l.id(), Source: missing, Columns: []string{"unit"}})
	is(t, err, refs.ErrNotFound)
	for _, name := range []string{"../out.csv", "/out.csv", "a//b"} {
		l.data["data"] = map[string]string{name: "unit\n"}
		_, err = l.Seal(study, me, SealRequest{RequestID: l.id(), Source: s, Domain: &d})
		is(t, err, refs.ErrInvalid)
	}
	l.data["data"] = map[string]string{"A.csv": "unit\n", "a.csv": "unit\n"}
	_, err = l.Seal(study, me, SealRequest{RequestID: l.id(), Source: s, Domain: &d})
	is(t, err, refs.ErrInvalid)

	// Data whose units nobody can name may be sealed, and are never called new.
	for name, content := range map[string]string{"no column": "person,y\nu1,1\n", "a blank key": "unit,y\nu1,1\n ,2\n", "no table": "unit,y\nu1,1,3\n", "nobody": "unit,y\n", "a broken row": "unit,y\nu1,1\nu2,1,3\n"} {
		l.data["data"] = map[string]string{"input.csv": content}
		p := l.plain(l.snap(s, &d), l.analysis("a"+l.id(), "y", "fast"))
		if e := l.show(l.locked("", 0, p).ID, 1).Eligibility; e.Independence != Unverified {
			t.Fatal(name, text(t, e))
		}
	}
}

// Before a run is authorized the core must not open the data. Here it could not
// even if it tried.
func TestSealedDataStayClosed(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	file := sealedDir(study, d.Data.Snapshot.ID) + "/files/input.csv"
	must(t, l.root().Chmod(file, 0))
	if _, err := l.root().ReadFile(file); err == nil {
		t.Skip("this disk has no permissions")
	}
	x := l.locked("p", 0, d)
	l.show("p", 1)
	l.grant(x, "main")
	_, err := l.PreviewPeek(study, me, Item{Snapshot: d.Data.Snapshot.ID}, ScopeContent)
	must(t, err)

	// What shows from outside is noticed.
	must(t, l.root().Chmod(file, 0600))
	i, err := l.root().Stat(file)
	must(t, err)
	b, err := l.root().ReadFile(file)
	must(t, err)
	for name, change := range map[string]func() error{
		"size": func() error { return l.root().WriteFile(file, append(b, '\n'), 0600) },
		"time": func() error { return l.root().Chtimes(file, start, start) },
		"gone": func() error { return l.root().Rename(file, file+".away") },
	} {
		must(t, change())
		_, err = l.lockIt(l.put("", 0, d))
		refused(t, err, "snapshot_changed")
		if name == "gone" {
			must(t, l.root().Rename(file+".away", file))
		}
		must(t, l.root().WriteFile(file, b, 0600))
		must(t, l.root().Chtimes(file, i.ModTime(), i.ModTime()))
	}
	_, err = l.lockIt(l.put("", 0, d))
	must(t, err)
}

func TestIndexIsNeeded(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	name := indexFile(study, d.Data.Snapshot.ID)
	b, err := l.root().ReadFile(name)
	must(t, err)
	for _, bad := range []string{"", strings.Replace(string(b), `"u1",`, "", 1), "{"} {
		must(t, l.root().WriteFile(name, []byte(bad), 0600))
		if bad == "" {
			must(t, l.root().Remove(name))
		}
		if e := l.show(l.put("", 0, d).ID, 1).Eligibility; e.Independence != Unverified {
			t.Fatal(text(t, e))
		}
	}
	must(t, l.root().WriteFile(name, b, os.FileMode(0600)))
	if e := l.show(l.put("", 0, d).ID, 1).Eligibility; e.Independence != New {
		t.Fatal(text(t, e))
	}
	l.pass(time.Minute)
}

package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func TestAnchorLimits(t *testing.T) {
	t.Parallel()
	a := Anchor{Text: "abcdEFGHIJKLmnopQRST", Caret: 5}
	for _, tc := range []struct{ label, text, want string }{
		{"60%", "abcd12345678mnopQRST", "rewritten"},
		{"below", "abcd123456789nopQRST", "missing"},
		{"short prefix", "abc12345678LmnopQRST", "missing"},
		{"short suffix", "abcdEFGHIJKL12345RST", "missing"},
		{"four suffix", "abcdEFGH12345678QRST", "rewritten"},
		{"punctuation", "abcd ，。 EFGHIJKLmnopQRST", "split"},
		{"repeated", "abcdEFGHIJKLmnopQRSTabcdEFGHIJKLmnopQRST", "ambiguous"},
	} {
		r := match(a, []record{{id: "r", text: []rune(tc.text)}})
		if r.Status != tc.want {
			t.Errorf("%s got %s want %s", tc.label, r.Status, tc.want)
		}
	}
	rs := []record{{id: "a", text: []rune("abcd")}, {id: "b", text: []rune("gap")}, {id: "c", text: []rune("EFGHIJKLmnopQRST")}}
	if r := match(a, rs); r.Status != "missing" || r.Caret != nil {
		t.Fatal("non-adjacent records joined")
	}
	for _, text := range []string{"abcd!EFGHIJKLmnopQRST", "abcd12345678mnopQRST"} {
		left := record{id: "a", text: []rune(text)}
		right := record{id: "b", text: []rune(text)}
		r := match(a, []record{left, right})
		if r.Status != "ambiguous" || len(r.Candidates) != 2 || r.Caret != nil {
			t.Fatal("multiple candidates auto-mapped")
		}
	}
}
func anchorCases(t *testing.T, f fixtures) {
	var sample struct {
		Synthetic bool
		Anchor
	}
	must(t, json.Unmarshal(data(t, samples+"/anchors/anchor.json"), &sample))
	a := sample.Anchor
	p := f.places[a.Run]
	a.Run = p.Run
	a.RunSHA256 = p.RunSHA256
	resolve := func(t *testing.T, f fixtures, a Anchor, name string) AnchorResult {
		t.Helper()
		dest := f.places[name]
		f.archive(t, a.Run)
		f.archive(t, dest.Run)
		r, e := ResolveAnchor(f.runs, a, dest.Run, dest.RunSHA256)
		must(t, e)
		return r
	}
	check := func(t *testing.T, r AnchorResult, status, record string, at int) {
		t.Helper()
		if r.Status != status {
			t.Fatalf("status %s reason %s want %s", r.Status, r.Reason, status)
		}
		if record == "" {
			if r.Caret != nil {
				t.Fatal("not unique but mapped")
			}
			return
		}
		if r.Caret == nil || r.Caret.Record != record || r.Caret.Offset != at {
			t.Fatalf("%s mapping want %s %d", status, record, at)
		}
	}
	for _, name := range []string{"long-split", "long-across"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := f.local(t)
			for _, i := range []int{42, 43, 44} {
				b := a
				b.Caret = i
				r := resolve(t, f, b, name)
				id, off := a.Record, a.Start+i
				if i > 43 {
					if name == "long-split" {
						off++
					} else {
						id = "c00982"
						off = i - 43
					}
				}
				check(t, r, "split", id, off)
				if r.Caret.Boundary != (i == 43) || len(r.Candidates) != 1 || len(r.Candidates[0].Parts) != 2 || r.Candidates[0].Parts[0].Before != a.Before || r.Candidates[0].Parts[1].After != a.After {
					t.Fatal("split context")
				}
			}
		})
	}
	t.Run("rewritten", func(t *testing.T) {
		t.Parallel()
		f := f.local(t)
		for _, i := range []int{20, 43, 56} {
			b := a
			b.Caret = i
			r := resolve(t, f, b, "long-rewritten")
			id := a.Record
			if i == 43 {
				id = ""
			}
			check(t, r, "rewritten", id, a.Start+i)
			c := r.Candidates[0]
			if c.Prefix != 37 || c.Suffix != 33 || len(c.Diff) == 0 {
				t.Fatal("rewrite spans")
			}
			var old, now strings.Builder
			for _, d := range c.Diff {
				if d.Op != "insert" {
					old.WriteString(d.Text)
				}
				if d.Op != "delete" {
					now.WriteString(d.Text)
				}
			}
			if old.String() != a.Text || now.String() != c.Parts[0].Text {
				t.Fatal("lossy diff")
			}
		}
	})
	t.Run("exact-moved-ambiguous-missing", func(t *testing.T) {
		t.Parallel()
		f := f.local(t)
		check(t, resolve(t, f, a, "long-base"), "exact", a.Record, a.Start+a.Caret)
		b := a
		b.End = b.Start + 30
		b.Text = string([]rune(a.Text)[:30])
		b.After = string([]rune(a.Text)[30:70])
		b.Caret = 10
		check(t, resolve(t, f, b, "long-rewritten"), "moved", a.Record, b.Start+10)
		r := resolve(t, f, a, "long-ambiguous")
		check(t, r, "ambiguous", "", 0)
		if len(r.Candidates) != 2 {
			t.Fatal("candidate count")
		}
		for i, id := range []string{"c00982", "c00983"} {
			c := r.Candidates[i].Parts[0]
			if c.Record != id || c.Start != 6 || c.End != 85 || c.Before == "" || c.After == "" {
				t.Fatal("candidate context")
			}
		}
		r = resolve(t, f, a, "A")
		check(t, r, "missing", "", 0)
		if r.Reason != "not_found" {
			t.Fatal("not_found")
		}
		b = a
		b.RunSHA256 = strings.Repeat("0", 64)
		if r = resolve(t, f, b, "long-base"); r.Reason != "content_changed" || r.Caret != nil {
			t.Fatal("wrong original hash")
		}
	})
	for _, reason := range []string{"moved", "permission", "content_changed"} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			runs := t.TempDir()
			if reason == "permission" {
				probe, err := os.MkdirTemp(runs, "permission-")
				must(t, err)
				must(t, os.Chmod(probe, 0))
				_, readErr := os.ReadDir(probe)
				must(t, os.Chmod(probe, 0700))
				must(t, os.Remove(probe))
				if readErr == nil {
					t.Skip("此檔案系統不執行權限位")
				}
				if !os.IsPermission(readErr) {
					t.Fatal("permission probe", readErr)
				}
			}
			dir := filepath.Join(runs, a.Run)
			must(t, os.CopyFS(dir, os.DirFS(filepath.Join(f.runs, a.Run))))
			must(t, os.WriteFile(filepath.Join(runs, "RECEIPTS.jsonl"), data(t, filepath.Join(f.runs, "RECEIPTS.jsonl")), 0600))
			resolveCopy := func() AnchorResult { r, e := ResolveAnchor(runs, a, a.Run, a.RunSHA256); must(t, e); return r }
			check(t, resolveCopy(), "exact", a.Record, a.Start+a.Caret)
			switch reason {
			case "moved":
				must(t, os.Rename(dir, dir+"-old"))
			case "permission":
				must(t, os.Chmod(dir, 0))
				defer os.Chmod(dir, 0700)
				if _, err := os.ReadDir(dir); !os.IsPermission(err) {
					t.Fatal("chmod 000 did not make run unreadable")
				}
			case "content_changed":
				must(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte("{}"), 0600))
			}
			r := resolveCopy()
			check(t, r, "missing", "", 0)
			if r.Reason != reason {
				t.Fatal("reason", r.Reason)
			}
		})
	}
	t.Run("relink", func(t *testing.T) {
		t.Parallel()
		s := fresh(t)
		w := edit("write", "base", 1)
		w.Anchors = []Anchor{a}
		put(t, s, w)
		b := a
		b.Caret++
		w = edit("relink", "base", 2)
		w.Event = nil
		w.Anchors = []Anchor{b}
		w.Relinks = &Relink{1, "synthetic", "2026-01-02T03:04:05Z"}
		put(t, s, w)
		old, e := s.ReadBreakpoint("bp", 1)
		must(t, e)
		r, e := s.Restore()
		must(t, e)
		if fs.Digest(old.Anchors) != fs.Digest([]Anchor{a}) || !reflect.DeepEqual(r.Anchors, w.Anchors) || r.Target.Pos.Version != 1 || r.LatestVersion != 2 {
			t.Fatal("relink lost history")
		}
	})
}

func TestRewriteEdges(t *testing.T) {
	t.Parallel()
	a := Anchor{Text: "abcdEFGHIJKLmnopQRST"}
	for _, tc := range []struct{ offset, want int }{{3, 3}, {4, -1}, {11, -1}, {12, 7}, {20, 15}} {
		a.Caret = tc.offset
		r := match(a, []record{{id: "x", text: []rune("abcdXYZmnopQRST")}})
		if r.Status != "rewritten" || tc.want < 0 && r.Caret != nil || tc.want >= 0 && (r.Caret == nil || r.Caret.Offset != tc.want) {
			t.Errorf("offset %d want %d", tc.offset, tc.want)
		}
	}
}

// F5 揭露缺陷。插入與刪除的重複區有多種最大對齊，兩側為成功對照。
func TestRewriteAlignments(t *testing.T) {
	t.Parallel()
	for _, ch := range []string{"X", "字", "😀"} {
		before, after := "前", "後"
		if ch == "X" {
			before, after = "", ""
		}
		short := "abcd" + ch + ch + "efgh"
		long := "abcd" + ch + ch + ch + "efgh"
		for _, tc := range []struct {
			op, old, now  string
			right, mapped int
		}{
			{"insert", short, long, 7, 8}, {"delete", long, short, 8, 7},
		} {
			for _, at := range []int{3, 5, tc.right} {
				r := match(Anchor{Text: tc.old, Caret: at}, []record{{id: "r", text: []rune(before + tc.now + after)}})
				if r.Status != "rewritten" || len(r.Candidates) != 1 {
					t.Fatal("candidate lost")
				}
				c := r.Candidates[0]
				if c.Prefix != 6 || c.Suffix != 4 || len(c.Diff) == 0 || c.Parts[0].Before != before || c.Parts[0].After != after {
					t.Fatal("display alignment or context lost")
				}
				if at == 5 {
					if r.Caret != nil {
						t.Errorf("%s ambiguous caret mapped to %d", tc.op, r.Caret.Offset)
					}
				} else {
					want := at
					if at == tc.right {
						want = tc.mapped
					}
					if r.Caret == nil || r.Caret.Offset != len([]rune(before))+want {
						t.Errorf("%s unique mapping lost at %d", tc.op, at)
					}
				}
			}
		}
	}
}

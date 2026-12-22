package branch

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func TestOriginalRegistrations(t *testing.T) {
	for _, set := range []string{"p03", "p04"} {
		t.Run(set, func(t *testing.T) {
			src := "testdata/" + set
			tmp := t.TempDir()
			work := tmp + "/work"
			runs := tmp + "/runs"
			original := os.Getenv("ARIADNE_ORIGINALS")
			if original == "" {
				must(t, os.CopyFS(work, os.DirFS(src)))
				must(t, os.Mkdir(runs, 0700))
			} else {
				work = filepath.Join(original, set, "work")
				runs = filepath.Join(original, set, "runs")
			}
			for i := 0; i < 2; i++ {
				d, e := Open(runs, work)
				must(t, e)

				id := "synthetic-run"
				reg := "requests/" + id + ".json"
				b, e := readJSON[Binding](d.work, reg)
				must(t, e)
				raw := encode(b)
				if set == "p04" {
					raw = b.record()
					names, e := list(d.work, "requests")
					must(t, e)
					for _, n := range names {
						if strings.HasPrefix(n, "preview-") {
							j, e := readJSON[jobs.Binding](d.work, "requests/"+n)
							must(t, e)
							if j.Kind != "preview" || j.Proposal != b.Proposal {
								t.Fatal(j)
							}
						}
					}
				}
				if !bytes.Equal(raw, read(t, src+"/"+reg)) {
					t.Fatal("registration changed")
				}
				log := "ledger/" + id + ".jsonl"
				v, last := parseStages(read(t, work+"/"+log), id)
				if v != *b || last != "published" {
					t.Fatal("journal mismatch")
				}
				_, e = transaction(d, func(d *Dispatcher, c conflicts) (*Binding, error) {
					if err := c.check(*b); err != nil {
						return nil, err
					}
					return readJSON[Binding](d.work, reg)
				})
				must(t, e)
				u, e := readJSON[Reservation](d.work, b.use())
				must(t, e)
				if u.Binding != *b || u.Result.Status != "succeeded" {
					t.Fatal(u)
				}
				if original != "" {
					r, e := d.Run(Request{Proposal: b.Proposal, Authorization: b.Authorization, RequestID: id, RequestedBy: "synthetic"})
					must(t, e)
					if *r != *u.Result {
						t.Fatal(r)
					}
					t.Log("retry", i, r.Run)
				}
				names, e := list(d.work, b.uses())
				must(t, e)
				if len(names) != 1 {
					t.Fatal(names)
				}
				for _, p := range []string{reg, log, b.use()} {
					if !bytes.Equal(read(t, src+"/"+p), read(t, work+"/"+p)) {
						t.Fatal(p)
					}
				}
				d.Close()
			}
		})
	}
}

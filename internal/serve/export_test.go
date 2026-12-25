package serve

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// A finished search and what was imported stop neither kind of export. Neither
// carries them, and a handoff lists each file as left out.
func TestExportsAfterASearch(t *testing.T) {
	f, me, study := t04.New(t), refs.Researcher(), refs.Study{ID: "t04", Synthetic: true}
	f.Load(t, "A")
	databases(t, f.Work)
	b := openBench(t, f.Runs, f.Work)
	allow(t, b.d.Jobs(), study)
	out, e := b.Search().Run(t.Context(), study, me, asking("first", "one", "reply speed"))
	must(t, e)
	if out.State != library.Finished || out.Record == nil {
		t.Fatalf("%+v", out)
	}
	for _, id := range []string{"a", "b"} {
		sha, e := b.Library.AddFile(study, me, []byte("PRIVATE_TEXT_"+id))
		must(t, e)
		_, e = b.Library.AddSource(study, me, library.SourceRequest{Head: library.Head{RequestID: "source-" + id, ID: id},
			Article: library.Article{Title: "PRIVATE_TITLE_" + id, Edition: "published", File: library.File{SHA256: sha, Kind: "text"}}})
		must(t, e)
	}
	var literature []string
	for _, dir := range []string{"library", "search-egress"} {
		must(t, filepath.WalkDir(filepath.Join(f.Work, dir), func(p string, d os.DirEntry, e error) error {
			if e == nil && !d.IsDir() && !strings.HasPrefix(d.Name(), "._") {
				rel, _ := filepath.Rel(f.Work, p)
				literature = append(literature, "workspace/"+filepath.ToSlash(rel))
			}
			return e
		}))
	}
	if len(literature) < 6 { // two texts, two articles, the results and what was sent
		t.Fatal(literature)
	}

	for _, q := range []bundle.Request{{Profile: bundle.Handoff}, {Profile: bundle.Share, Question: "合成问题", Settings: bundle.Settings{SmallCellK: 5}}} {
		q.Study = bundle.Study(study)
		t.Run(string(q.Profile), func(t *testing.T) {
			plan, e := bundle.Preview(f.Runs, f.Work, q)
			if e != nil {
				t.Fatalf("preview: %#v", e)
			}
			id := "export-" + string(q.Profile)
			if _, e = bundle.Export(f.Runs, f.Work, bundle.ExportRequest{Request: q, RequestID: id, PreviewSHA256: plan.PreviewSHA256}); e != nil {
				t.Fatalf("export: %#v", e)
			}
			told := map[string]bundle.Decision{}
			for _, it := range plan.Items {
				told[it.Path] = it.Decision
			}
			for _, name := range literature {
				if q.Profile == bundle.Handoff && told[name] != bundle.Withhold {
					t.Errorf("%s is %q in the list", name, told[name])
				}
			}
			z, e := zip.OpenReader(filepath.Join(f.Work, "bundles", id+".zip"))
			must(t, e)
			defer z.Close()
			for _, m := range z.File {
				r, e := m.Open()
				must(t, e)
				raw, e := io.ReadAll(r)
				must(t, errors.Join(e, r.Close()))
				for _, words := range []string{"PRIVATE_", "reply speed", "合成文章"} {
					if strings.Contains(string(raw), words) {
						t.Errorf("%s carries %s", m.Name, words)
					}
				}
			}
		})
	}
}

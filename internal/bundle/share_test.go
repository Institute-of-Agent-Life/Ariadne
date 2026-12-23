package bundle

import (
	"bytes"
	"encoding/json"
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
	const name = "workspace/notes/synthetic-study/b/n/v1.json"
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

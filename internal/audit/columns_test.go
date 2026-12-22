package audit

import (
	"bytes"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func TestColumns(t *testing.T) {
	t.Parallel()
	f := t04.New(t)
	for _, name := range []string{"B", "joint-spec", "joint-sample"} {
		id := f.Add(t, name, name, nil)
		a, e := Run(f.Runs, id)
		t04.Must(t, e)
		if !a.OK() {
			t.Fatal(name, a.Checks[3])
		}
		v, e := estmodel.Archive(f.Runs, id)
		t04.Must(t, e)
		data, e := estmodel.File(v, "output", "out/frame.csv")
		v.Close()
		t04.Must(t, e)
		line, _, _ := bytes.Cut(data, []byte("\n"))
		t.Logf("%s frame %s", name, line)
	}
	for _, tc := range []struct{ name, code, reason, col string }{
		{"app", `for row in frame: del row["app"]`, "missing_column", "app"},
		{"month", `for row in frame: del row["month"]`, "missing_column", "month"},
		{"key", `for row in frame: del row["unit"]`, "missing_column", "unit"},
		{"x", `for row in frame: del row["x"]`, "missing_column", "x"},
		{"y", `for row in frame: del row["y"]`, "missing_column", "y"},
		{"unknown", `for row in frame: row["memo"]="ok"`, "", "memo"},
		{"correct-extra", `frame=make_frame(dict(state,terms=["x","lag_active"]),units)`, "unexpected_variable", "lag_active"},
		{"I4-app", `frame[0]["app"]="a04"`, "value_mismatch", "app"},
		{"I4-month", `frame[0]["month"]="2025-01"`, "value_mismatch", "month"},
	} {
		id := f.Add(t, tc.name, "B", func(t *testing.T, s t04.Source) {
			const write = `    (OUT/"frame.csv").write_text(encode(frame))`
			s.Script(t, write, "    "+tc.code+"\n"+write)
		})
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a, e := Run(f.Runs, id)
			t04.Must(t, e)
			c := a.Checks[3]
			if tc.reason == "" {
				if !a.OK() || !bytes.Contains(t04.JSON(t, a), []byte(`"unrecognized_columns":["memo"]`)) {
					t.Fatal("unreported memo")
				}
				return
			}
			if c.Status != Mismatch || len(c.Items) != 1 || c.Items[0].Reason != tc.reason || c.Items[0].Variable != tc.col || tc.reason == "value_mismatch" && c.Items[0].Key != "a01-2025-02" {
				t.Fatalf("want %s %s got %.200s", tc.reason, tc.col, t04.JSON(t, c))
			}
		})
	}
}

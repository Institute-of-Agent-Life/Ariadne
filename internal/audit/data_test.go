package audit

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

// For the frame of a plain model RunData gives exactly what Run gives.
func TestRunData(t *testing.T) {
	t.Parallel()
	f := t04.New(t)
	f.Load(t, "A", "D", "variants/frame-missing/C")
	for name, id := range f.IDs {
		strict, err := Run(f.Runs, id)
		t04.Must(t, err)
		v, err := estmodel.Archive(f.Runs, id)
		t04.Must(t, err)
		defer v.Close()
		m, err := estmodel.OpenDeclared(v)
		t04.Must(t, err)
		d, err := lineage.OpenData(filepath.Join(f.Runs, id))
		t04.Must(t, err)
		a := RunData(v, m, d)
		if string(t04.JSON(t, a)) != string(t04.JSON(t, strict)) || !slices.Equal(a.Keys, strict.Keys) || len(a.Unused) != 0 || a.FrameFile == "" || a.FrameKey == "" || len(a.Period) != 2 {
			t.Fatalf("%s\n%s\n%s", name, t04.JSON(t, a), t04.JSON(t, strict))
		}
	}
}

// A frame may carry declared variables that the model does not use. They are
// listed, and a wrong value among them is still found.
func TestRunDataListsUnusedVariables(t *testing.T) {
	t.Parallel()
	f := t04.New(t)
	const write = `    (OUT/"frame.csv").write_text(encode(frame))`
	const more = `frame=make_frame(dict(state,terms=["x","lag_active"]),units)`
	for name, code := range map[string]string{"extra": more, "wrong": more + `; frame[0]["lag_active"]=99`} {
		id := f.Add(t, name, "B", func(t *testing.T, s t04.Source) { s.Script(t, write, "    "+code+"\n"+write) })
		v, err := estmodel.Archive(f.Runs, id)
		t04.Must(t, err)
		defer v.Close()
		m, err := estmodel.OpenDeclared(v)
		t04.Must(t, err)
		d, err := lineage.OpenData(filepath.Join(f.Runs, id))
		t04.Must(t, err)
		a := RunData(v, m, d)
		if !slices.Equal(a.Unused, []string{"lag_active"}) || a.Checks[3].Counts["unexpected_variable"] != 0 || a.OK() != (name == "extra") {
			t.Fatalf("%s %v %+v", name, a.Unused, a.Checks[3])
		}
		if strict, err := Run(f.Runs, id); err != nil || strict.Checks[3].Counts["unexpected_variable"] != 1 || strict.Unused != nil {
			t.Fatal(name, strict, err)
		}
	}
}

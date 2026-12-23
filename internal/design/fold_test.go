package design

import (
	"bytes"
	"encoding/json"
	"go/format"
	"os"
	"os/exec"
	"testing"
)

// The checker of the sample folds with Python. Every character that its version
// of Unicode knows has to come out the same.
func TestFold(t *testing.T) {
	t.Parallel()
	out, err := exec.Command("/usr/bin/python3", "-I", "-c", `
import json,unicodedata
print(json.dumps({c:c.casefold() for c in map(chr,range(0x110000)) if unicodedata.category(c) not in ("Cn","Cs")}))`).Output()
	must(t, err)
	var want map[string]string
	must(t, json.Unmarshal(out, &want))
	if len(want) < 280_000 {
		t.Fatal(len(want))
	}
	for c, f := range want {
		if got := fold(c); got != f {
			t.Errorf("%q: got %q, want %q", c, got, f)
		}
		if fold(f) != f {
			t.Errorf("%q changes when it is folded again", f)
		}
	}
	for a, b := range map[string]string{"Straße": "STRASSE", "ŉ": "ʼN", "ﬃ": "FFI", "ΣΊΣΥΦΟΣ": "σίσυφος", "K1": "k1"} {
		if fold(a) != fold(b) {
			t.Error(a, b)
		}
	}
}

func TestFoldTable(t *testing.T) {
	t.Parallel()
	text, err := exec.Command("/usr/bin/python3", "-I", "testdata/fold.py").Output()
	must(t, err)
	want, err := format.Source(text)
	must(t, err)
	got, err := os.ReadFile("fold_table.go")
	must(t, err)
	if !bytes.Equal(got, want) {
		t.Fatal("the table is not what its script prints")
	}
}

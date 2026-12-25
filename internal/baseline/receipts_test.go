package baseline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Whoever keeps the outcome of a verification has to repeat it once the shared file
// says something else of that run, and need not for the sake of other runs.
func TestReceiptsOf(t *testing.T) {
	runs := t.TempDir()
	name := filepath.Join(runs, receiptPath)
	digest := strings.Repeat("a", 64)
	one := `{"type":"run","run_id":"one","run_json_sha256":"x","manifest_sha256":"y","status":"succeeded","ended_at":"z"}` + "\n"
	two := strings.ReplaceAll(one, `"one"`, `"two"`)
	of := func(text string) string {
		t.Helper()
		must(t, os.WriteFile(name, []byte(text), 0600))
		r := ReadReceipts(runs)
		if r.SHA256 != sum(text) || r.Of("one") == "" {
			t.Fatal(r.SHA256, r.Of("one"))
		}
		return r.Of("one")
	}
	was := of(one)
	for what, text := range map[string]string{"another run": one + two, "another one before": two + one, "a line of no run": one + "{\n", "said twice": one + one} {
		if of(text) != was {
			t.Error(what, "counts")
		}
	}
	for what, text := range map[string]string{
		"no receipt":       two,
		"another digest":   strings.Replace(one, `"x"`, `"w"`, 1),
		"an empty list":    strings.Replace(one, `"type"`, `"scripts":{},"type"`, 1),
		"another end":      strings.Replace(one, "succeeded", "failed", 1),
		"two that differ":  one + strings.Replace(one, `"x"`, `"w"`, 1),
		"about to accept":  one + `{"type":"accept_intent","run_id":"one","acceptance_sha256":"` + digest + `"}` + "\n",
		"accepted":         one + `{"type":"accepted","run_id":"one","acceptance_sha256":"` + digest + `"}` + "\n",
		"a bad acceptance": one + `{"type":"accepted","run_id":"one","acceptance_sha256":"?"}` + "\n",
	} {
		if of(text) == was {
			t.Error(what, "does not count")
		}
	}
	must(t, os.Remove(name))
	if r := ReadReceipts(runs); r.SHA256 != "" || r.Of("one") == was {
		t.Error("no file at all is as good as the one before")
	}
}

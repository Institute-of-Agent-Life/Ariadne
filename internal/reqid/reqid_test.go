package reqid

import (
	"testing"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func TestChild(t *testing.T) {
	// printf '6:parent6:branch2:ab' | shasum -a 256
	if got := Child("parent", "branch", "ab"); got != "c-8408b6a7d08a57dfed7a450a93b3210dc4092755" {
		t.Fatal(got)
	}
	seen := map[string]bool{}
	for _, parts := range [][]string{{}, {""}, {"ab"}, {"a", "b"}, {"a", "b", ""}, {"", "ab"}, {"1:a", "b"}, {"研究"}} {
		id := Child("parent", parts...)
		if seen[id] || len(id) != 42 || !fs.ID(id) {
			t.Fatal(parts, id)
		}
		seen[id] = true
	}
	if Child("a", "b") == Child("ab") {
		t.Fatal("the parent runs into its first part")
	}
}

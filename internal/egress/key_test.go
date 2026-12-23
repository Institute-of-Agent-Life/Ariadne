package egress

import "testing"

// A key is stopped wherever it stands. A word that only ends like the beginning
// of one is not.
func TestKeyInAWord(t *testing.T) {
	c := fixture(t)
	for text, shown := range map[string]bool{
		"risk-averse task-based ask-1 desk-research": true,
		"copy-agent-wsk-v3":                          true,
		`C:\risk-models`:                             true,
		"sk-live":                                    false,
		"key:SK-live":                                false,
		"用sk-live":                                   false,
		"my_sk-live 5sk-live":                        false,
		`{"note":"first\nsk-live"}`:                  false,
		`{"note":"first\u000ask-live"}`:              false,
	} {
		if (c.Log([]byte(text)) != "") != shown {
			t.Errorf("%s: shown %v", text, !shown)
		}
	}
}

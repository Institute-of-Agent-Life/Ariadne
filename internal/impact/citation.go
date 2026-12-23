package impact

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Citation is one version of a reference to a passage. The digests are those of
// the content: of the work, and of the words of the passage.
type Citation struct {
	Work    string
	Content string
	Passage string
	Page    string
}

var nothing = hex.EncodeToString(sha256.New().Sum(nil))

func isDigest(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size && s == strings.ToLower(s)
}

// CompareCitations tells whether only the page of a citation changed.
func CompareCitations(old, new Citation) Verdict {
	for _, c := range []Citation{old, new} {
		// An empty text is equal to any other that could not be read.
		if c.Work == "" || !isDigest(c.Content) || !isDigest(c.Passage) || c.Content == nothing || c.Passage == nothing {
			return unsureOf("citation", "missing", "缺少文献或段落的内容摘要")
		}
	}
	out := []Verdict{}
	for _, f := range []struct{ part, old, new, reason string }{
		{"citation.work", old.Work, new.Work, "引用的文献不同"},
		{"citation.content", old.Content, new.Content, "文献的内容不同"},
		{"citation.passage", old.Passage, new.Passage, "引用的段落内容不同"},
	} {
		if f.old != f.new {
			out = append(out, decided([]Basis{{Part: f.part, Rule: "citation", Reason: f.reason}}, Value))
		}
	}
	if len(out) > 0 {
		return join(out...)
	}
	if old.Page != new.Page {
		return cosmetic("citation.page", "文献和段落的内容相同，只有页码不同")
	}
	return cosmetic("citation", "文献、段落和页码都相同")
}

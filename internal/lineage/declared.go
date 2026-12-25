package lineage

import (
	"encoding/json"
	"strconv"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Declared reads the study that a declaration names, also if it is wrong in other
// ways. It is false if the text is no declaration, or if it does not agree with the
// manifest on whether the study is synthetic.
func Declared(raw []byte, synthetic bool) (study string, ok bool) {
	// Names are compared exactly, which decoding into a struct would not do.
	var top, of map[string]json.RawMessage
	var schema string
	ok = jobs.UniqueJSON(raw) && json.Unmarshal(raw, &top) == nil && json.Unmarshal(top["schema"], &schema) == nil &&
		json.Unmarshal(top["study"], &of) == nil && json.Unmarshal(of["id"], &study) == nil &&
		schema == declarationSchema && string(top["synthetic"]) == strconv.FormatBool(synthetic) && idPattern.MatchString(study)
	if !ok {
		return "", false
	}
	return study, true
}

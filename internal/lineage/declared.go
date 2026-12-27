package lineage

import (
	"encoding/json"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Declared reads the study that a declaration names, also if it is wrong in other
// ways. It is false if the text is no declaration.
func Declared(raw []byte) (study refs.Study, ok bool) {
	// Names are compared exactly, which decoding into a struct would not do.
	var top, of map[string]json.RawMessage
	var schema string
	ok = jobs.UniqueJSON(raw) && json.Unmarshal(raw, &top) == nil && json.Unmarshal(top["schema"], &schema) == nil &&
		json.Unmarshal(top["study"], &of) == nil && json.Unmarshal(of["id"], &study.ID) == nil &&
		schema == declarationSchema && idPattern.MatchString(study.ID)
	says := string(top["synthetic"])
	if !ok || says != "true" && says != "false" {
		return refs.Study{}, false
	}
	study.Synthetic = says == "true"
	return study, true
}

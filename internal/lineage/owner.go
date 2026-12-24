package lineage

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// ErrOwner says that a run does not tell which study it belongs to.
var ErrOwner = errors.New("无法确定运行属于哪个研究")

// Owner says which study a run belongs to, also when the run failed, was refused
// or has a declaration that is wrong in other ways. It makes no run eligible. The
// archive has to be intact, and to hold its only declaration as registered.
func Owner(dir string) (study string, synthetic bool, err error) {
	v, err := baseline.OpenVerified(dir)
	if err != nil {
		return "", false, errors.Join(ErrOwner, err)
	}
	defer v.Close()
	// A refused run is opened without its manifest.
	raw, err := v.Evidence("manifest.json")
	var m baseline.Manifest
	if err != nil || json.Unmarshal(raw, &m) != nil {
		return "", false, errors.Join(ErrOwner, err)
	}
	list := declarations(m)
	if len(list) != 1 || !slices.Contains(v.Record.Inventory, baseline.Entry{Path: archived(list[0]), SHA256: list[0].SHA256}) {
		return "", false, ErrOwner
	}
	if raw, err = v.Evidence(archived(list[0])); err != nil {
		return "", false, errors.Join(ErrOwner, err)
	}
	// Names are compared exactly, which decoding into a struct would not do.
	var top, of map[string]json.RawMessage
	var schema string
	if !jobs.UniqueJSON(raw) || json.Unmarshal(raw, &top) != nil || json.Unmarshal(top["schema"], &schema) != nil ||
		json.Unmarshal(top["study"], &of) != nil || json.Unmarshal(of["id"], &study) != nil ||
		schema != declarationSchema || string(top["synthetic"]) != strconv.FormatBool(m.Synthetic) || !idPattern.MatchString(study) {
		return "", false, ErrOwner
	}
	return study, m.Synthetic, nil
}

// declarations are the files that a manifest registers as one.
func declarations(m baseline.Manifest) (out []baseline.Source) {
	for _, f := range m.Files {
		if f.Role == "support" && strings.HasSuffix(f.Path, ".lineage.json") {
			out = append(out, f)
		}
	}
	return out
}

func archived(f baseline.Source) string { return "evidence/files/" + f.Path }

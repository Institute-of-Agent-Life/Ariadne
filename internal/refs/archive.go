package refs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Archive resolves a run, and a script as <run>/<path in its manifest>, from
// the archived runs. Trust says whether the run belongs to the study and may
// serve as evidence. The archive itself was verified before it is asked.
type Archive struct {
	Runs  string
	Trust func(s Study, run, sha256 string) error
}

func (a Archive) Resolve(r Ref) (Object, error) {
	run, script, named := strings.Cut(r.ID, "/")
	if r.Kind != "run" && r.Kind != "script" || a.Trust == nil {
		return Object{}, ErrKind
	}
	if !fs.ID(run) || named != (r.Kind == "script") || r.Version != 0 {
		return Object{}, ErrNotFound
	}
	v, err := baseline.OpenVerified(filepath.Join(a.Runs, run))
	if errors.Is(err, os.ErrNotExist) {
		return Object{}, ErrNotFound
	}
	if err != nil {
		return Object{}, fmt.Errorf("%w：%w", ErrDamaged, err)
	}
	defer v.Close()
	if err = a.Trust(r.Study, run, v.RunSHA256()); err != nil {
		return Object{}, err
	}
	o := Object{Ref: r}
	if !named {
		if o.Ref.SHA256 = v.RunSHA256(); o.Ref != r {
			return Object{}, ErrDigest
		}
		o.Content, err = json.Marshal(v.Record)
		return o, err
	}
	i := slices.IndexFunc(v.Manifest.Files, func(f baseline.Source) bool { return f.Path == script && f.Role == "script" })
	if i < 0 {
		return Object{}, ErrNotFound
	}
	if v.Manifest.Files[i].SHA256 != r.SHA256 {
		return Object{}, ErrDigest
	}
	text, err := v.Evidence("evidence/files/" + script)
	if err != nil {
		return Object{}, err
	}
	o.Content, err = json.Marshal(string(text))
	return o, err
}

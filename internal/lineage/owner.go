package lineage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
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
	return ownerOf(v)
}

func ownerOf(v *baseline.VerifiedRun) (study string, synthetic bool, err error) {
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

// named has what the archives with these digests say. They do not change.
var named sync.Map

// Identify adds the kind of its study to a task from before that was recorded, as far
// as the run says it that the task is based on. The task has to have kept the digest of
// that run, and the id of its study. What it is based on nobody changed since then, and
// nothing is written. A task of which that cannot be shown stays as it is.
func Identify(work *os.Root, runs string, t jobs.Task) jobs.Task {
	if t.Study == "" || t.Synthetic != jobs.Unsaid || t.ID != filepath.Base(t.ID) {
		return t
	}
	for _, name := range []string{"agent.json", "delegation.json"} {
		var of struct {
			Task   string `json:"task_id"`
			Base   string `json:"base_run"`
			SHA256 string `json:"base_run_sha256"`
		}
		raw, e := work.ReadFile("tasks/" + t.ID + "/" + name)
		if e != nil || json.Unmarshal(raw, &of) != nil || of.Task != t.ID || of.Base == "" || of.Base != filepath.Base(of.Base) {
			continue
		}
		key := [2]string{filepath.Join(runs, of.Base), of.SHA256}
		is, known := named.Load(key)
		if !known {
			v, e := baseline.OpenVerified(key[0])
			if e != nil {
				continue
			}
			id, synthetic, e := ownerOf(v)
			same := v.RunSHA256() == of.SHA256
			v.Close()
			if e != nil || !same {
				continue
			}
			is = refs.Study{ID: id, Synthetic: synthetic}
			named.Store(key, is)
		}
		if is := is.(refs.Study); is.ID == t.Study {
			t.Synthetic = jobs.KindOf(is.Synthetic)
			return t
		}
	}
	return t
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

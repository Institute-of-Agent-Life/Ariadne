package session

import (
	"cmp"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

type record struct {
	id    string
	order uint64
	text  []rune
}

func unavailable(e error) string {
	if errors.Is(e, os.ErrPermission) {
		return "permission"
	}
	return "content_changed"
}

// Read the declared collection order from verified evidence. Record content
// is supplied by lineage, never by the source pathname or the editor.
func records(runs, id, digest string) ([]record, string) {
	root, e := fs.Root(runs)
	if e != nil {
		if errors.Is(e, os.ErrNotExist) {
			return nil, "moved"
		}
		return nil, unavailable(e)
	}
	defer root.Close()
	if _, e = fs.Dir(root, false, id); e != nil {
		if errors.Is(e, os.ErrNotExist) {
			return nil, "moved"
		}
		return nil, unavailable(e)
	}
	dir := filepath.Join(runs, id)
	v, e := baseline.OpenVerified(dir)
	if e != nil {
		return nil, unavailable(e)
	}
	defer v.Close()
	if v.RunSHA256() != digest {
		return nil, "content_changed"
	}
	r := lineage.Open(dir)
	if !r.Eligibility.OK() {
		return nil, "content_changed"
	}
	level := r.Declaration.Levels["record"]
	csv, e := v.CSV(level.File)
	if e != nil || csv == nil {
		return nil, unavailable(e)
	}
	header, e := csv.Read()
	if e != nil {
		return nil, "content_changed"
	}
	key, order := slices.Index(header, level.Key), slices.Index(header, level.Columns["order"])
	if key < 0 || order < 0 {
		return nil, "content_changed"
	}
	var out []record
	seen := map[uint64]bool{}
	for {
		row, err := csv.Read()
		if err == io.EOF {
			break
		}
		if err != nil || len(row) != len(header) {
			return nil, "content_changed"
		}
		n, err := strconv.ParseUint(row[order], 10, 64)
		if err != nil || seen[n] {
			return nil, "content_changed"
		}
		seen[n] = true
		rec, err := r.Record(row[key])
		if err != nil || rec.Text == nil {
			return nil, "content_changed"
		}
		out = append(out, record{rec.Key, n, []rune(*rec.Text)})
	}
	slices.SortFunc(out, func(a, b record) int { return cmp.Compare(a.order, b.order) })
	return out, ""
}
func missing(reason string) AnchorResult { return AnchorResult{Status: "missing", Reason: reason} }

// ResolveAnchor verifies both run identities before considering content.
func ResolveAnchor(runs string, a Anchor, run, runSHA256 string) (AnchorResult, error) {
	if !a.valid() || !fs.ID(run) || !digestPattern.MatchString(runSHA256) {
		return AnchorResult{}, ErrInvalid
	}
	original, reason := records(runs, a.Run, a.RunSHA256)
	if reason != "" {
		return missing(reason), nil
	}
	i := slices.IndexFunc(original, func(r record) bool { return r.id == a.Record })
	if i < 0 || a.End > len(original[i].text) || fs.Hash([]byte(string(original[i].text))) != a.RecordSHA256 {
		return missing("content_changed"), nil
	}
	part := original[i].part(a.Start, a.End)
	if part.Text != a.Text || part.Before != a.Before || part.After != a.After {
		return missing("content_changed"), nil
	}
	current := original
	if run != a.Run || runSHA256 != a.RunSHA256 {
		current, reason = records(runs, run, runSHA256)
		if reason != "" {
			return missing(reason), nil
		}
	}
	return match(a, current), nil
}

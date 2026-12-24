package policy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// latestFile tells how many versions the policy of each study has, so that a lost
// one is missed. A version is written before it is listed, and the pending file goes
// last. Work from before the list has no version that says it was Listed.
const latestFile = "policy/latest.json"

// own are the names in the directory of the policies that are not of a study.
var own = []string{"pending.json", "latest.json", "volumes.json", "risks", "waiting", "reviews", "answers", "executors"}

// published is the last version, without one that is still being published.
func published(s *jobs.Store, study refs.Study) (Policy, error) {
	if !safe.MatchString(study.ID) {
		return Policy{}, ErrDenied
	}
	if _, e := s.Root.Lstat("policy/" + study.ID); e == nil && !slices.Contains(own, study.ID) {
		return Policy{}, &jobs.UnsaidError{Record: "policy/" + study.ID, Study: study.ID}
	}
	x, e := settled(func() (standing, error) { return look(s, study) })
	last := slices.Max(append(x.files, x.listed))
	if e == nil && (x.unlisted || last > 0 && !slices.Contains(x.files, last)) {
		e = x.loss(study, last)
	}
	if e != nil || last == 0 {
		return Policy{}, e
	}
	return Version(s, study, last)
}

// settled looks again while the list moves, as somebody without our lock may just
// have published what is not in it.
func settled(look func() (standing, error)) (standing, error) {
	for before := -1; ; {
		x, e := look()
		if e != nil || !x.unlisted || x.listed == before {
			return x, e
		}
		before = x.listed
	}
}

// lost is what is gone of the policy of a study, or nil. A last version that cannot
// be read is gone too.
func lost(s *jobs.Store, study refs.Study) (*jobs.Loss, error) {
	_, e := published(s, study)
	var gone *jobs.Loss
	if !errors.Is(e, ErrDenied) || !safe.MatchString(study.ID) {
		if errors.As(e, &gone) {
			return gone, nil
		}
		return nil, e
	}
	x, e := look(s, study)
	if e != nil {
		return nil, e
	}
	last := slices.Max(append(x.files, x.listed))
	x.files = slices.DeleteFunc(x.files, func(i int) bool { return i == last })
	return x.loss(study, last), nil
}

// Lost also asks all work that there ever was, so that the next version does not take
// the number of a lost one.
func Lost(s *jobs.Store, study refs.Study) (*jobs.Loss, error) {
	gone, e := lost(s, study)
	if gone == nil {
		return nil, e
	}
	known, unread, e := s.PolicyKnown(study)
	if e != nil {
		return nil, e
	}
	for ; gone.Last < known; gone.Last++ {
		gone.Missing = append(gone.Missing, gone.Last+1)
	}
	gone.Unread = unread
	return gone, nil
}

// standing is what there is of the versions of a study: the files, the number in the
// list, and whether a version should be in the list that is not.
type standing struct {
	files    []int
	listed   int
	unlisted bool
}

func (x standing) loss(study refs.Study, last int) *jobs.Loss {
	out := &jobs.Loss{Of: "研究 " + study.ID + "（真实）的策略", Dir: "policy/" + study.Dir(), Last: last}
	if study.Synthetic {
		out.Of = "研究 " + study.ID + "（合成）的策略"
	}
	if x.unlisted {
		out.List = latestFile
	}
	for i := 1; i <= last; i++ {
		if !slices.Contains(x.files, i) {
			out.Missing = append(out.Missing, i)
		}
	}
	return out
}

// latest reads the list. It is nil if there is none, or none that can be read.
func latest(s *jobs.Store) (map[string]int, error) {
	var last map[string]int
	if e := load(s, latestFile, &last); errors.Is(e, os.ErrNotExist) {
		return nil, nil
	} else if e != nil {
		return nil, e
	}
	return last, nil
}

func look(s *jobs.Store, study refs.Study) (x standing, e error) {
	var m Change // read first, as it goes last
	if e = load(s, pendingFile, &m); e != nil && !errors.Is(e, os.ErrNotExist) {
		return x, jobs.ErrUnverified
	}
	last, damaged := latest(s)
	mine, unfinished := study.Dir(), refs.Study{ID: m.Policy.Study, Synthetic: m.Policy.Synthetic == jobs.Synthetic}.Dir()
	x.listed, x.unlisted = last[mine], damaged != nil
	if mine == unfinished && x.listed == m.Version {
		x.listed--
	}
	dirs := []string{mine}
	if last == nil { // if any study was in it, nobody knows what else was
		all, e := fs.ReadDir(s.Root.FS(), "policy")
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return x, e
		}
		for _, d := range all {
			if _, _, ok := versionfs.ParseStudy(d.Name()); ok && d.Name() != mine {
				dirs = append(dirs, d.Name())
			}
		}
	}
	for _, dir := range dirs {
		versions, e := versionsIn(s, dir)
		if e != nil {
			return x, e
		}
		for _, i := range versions {
			if dir == unfinished && i == m.Version {
				continue
			}
			if dir == mine {
				x.files = append(x.files, i)
			}
			var v Policy
			x.unlisted = x.unlisted || i > x.listed && load(s, fmt.Sprintf("policy/%s/v%d.json", dir, i), &v) == nil && v.Listed
		}
	}
	return x, nil
}

func versionsIn(s *jobs.Store, dir string) (out []int, e error) {
	files, e := fs.ReadDir(s.Root.FS(), "policy/"+dir)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	for _, f := range files {
		if strings.HasPrefix(f.Name(), "v") && strings.HasSuffix(f.Name(), ".json") {
			i, e := strconv.Atoi(strings.TrimSuffix(f.Name()[1:], ".json"))
			if e != nil {
				return nil, e
			}
			out = append(out, i)
		}
	}
	return out, nil
}

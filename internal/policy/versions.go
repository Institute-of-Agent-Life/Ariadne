package policy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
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
	x, e := known(s, study)
	if e != nil {
		return Policy{}, e
	}
	if !x.whole() {
		return Policy{}, x.loss(study)
	}
	if x.last() == 0 {
		return Policy{}, nil
	}
	return Version(s, study, x.last())
}

func known(s *jobs.Store, study refs.Study) (standing, error) {
	if !safe.MatchString(study.ID) {
		return standing{}, ErrDenied
	}
	if _, e := s.Root.Lstat("policy/" + study.ID); e == nil && !slices.Contains(own, study.ID) {
		return standing{}, &jobs.UnsaidError{Record: "policy/" + study.ID, Study: study.ID}
	}
	return settled(func() (standing, error) { return look(s, study) })
}

// settled looks again before it says that something is gone, as somebody without
// our lock may see the files of a publication one after another.
func settled(look func() (standing, error)) (standing, error) {
	x, e := look()
	for e == nil && !x.whole() {
		before := x
		if x, e = look(); reflect.DeepEqual(x, before) {
			break
		}
	}
	return x, e
}

// Lost is what is gone of the policy of a study, or nil. Until the researcher has
// published after it, no other publication goes on. The last version is gone too if it
// cannot be read, and so is an earlier one that some work went by. Work that does not
// say its version may know of a later one.
func Lost(s *jobs.Store, study refs.Study) (*jobs.Loss, error) {
	x, e := known(s, study)
	if e != nil {
		return nil, e
	}
	u, e := s.Uses()
	if e != nil {
		return nil, e
	}
	seen := repaired(s, study)
	last, damaged := x.last(), false
	x.files = slices.DeleteFunc(x.files, func(n int) bool {
		if _, e := Version(s, study, n); e == nil || n != last && !went(s, u, study, n) {
			return false
		}
		damaged = damaged || n == last || !slices.Contains(seen.Missing, n)
		return true
	})
	unread := slices.DeleteFunc(u.Unread, func(id string) bool { return slices.Contains(seen.Unread, id) })
	if x.whole() && !damaged && len(unread) == 0 {
		return nil, nil
	}
	x.used = max(x.used, last, highest(u, study)) // also a number that only a damaged file has
	gone := x.loss(study)
	gone.Unread = unread
	return gone, nil
}

// highest is the last version that work went by, also work that may be of another
// study, so that no version takes the number of one that was lost.
func highest(u jobs.Uses, study refs.Study) int {
	return slices.Max(slices.Concat([]int{0}, u.Policies[study.Dir()], u.Policies[study.ID], u.Policies[""]))
}

// went reports whether work went by a version. Work that does not say the kind of its
// study went by that of the other one, if that is there.
func went(s *jobs.Store, u jobs.Uses, study refs.Study, n int) bool {
	if slices.Contains(u.Policies[study.Dir()], n) {
		return true
	}
	_, e := Version(s, refs.Study{ID: study.ID, Synthetic: !study.Synthetic}, n)
	return e != nil && slices.Contains(u.Policies[study.ID], n)
}

// repaired is all that the researcher has seen to be gone.
func repaired(s *jobs.Store, study refs.Study) (all jobs.Loss) {
	versions, _ := versionsIn(s, study.Dir())
	for _, i := range versions {
		if p, e := Version(s, study, i); e == nil && p.Repaired != nil {
			all.Missing = append(all.Missing, p.Repaired.Missing...)
			all.Unread = append(all.Unread, p.Repaired.Unread...)
		}
	}
	return all
}

// forgotten reports a version that is gone for certain: it has no file, or the
// researcher published another one because it could not be read.
func forgotten(s *jobs.Store, study refs.Study, n int) bool {
	_, e := s.Root.Lstat(versionFile(study, n))
	return errors.Is(e, os.ErrNotExist) || slices.Contains(repaired(s, study).Missing, n)
}

// Next is the version that was published after another one. Its number can be higher
// than the next, as some work may have gone by that.
func Next(s *jobs.Store, study refs.Study, n int) (Policy, error) {
	return beside(s, study, func(i int) bool { return i > n }, slices.Min[[]int])
}

func beside(s *jobs.Store, study refs.Study, where func(int) bool, pick func([]int) int) (Policy, error) {
	versions, e := versionsIn(s, study.Dir())
	if e != nil {
		return Policy{}, e
	}
	if versions = slices.DeleteFunc(versions, func(i int) bool { return !where(i) }); len(versions) == 0 {
		return Policy{}, os.ErrNotExist
	}
	return Version(s, study, pick(versions))
}

// standing is what there is of the versions of a study: the files, the number in the
// list, the one that work went by, and whether a version should be in the list that
// is not.
type standing struct {
	files    []int
	listed   int
	used     int
	unlisted bool
}

func (x standing) last() int { return slices.Max(append(x.files, x.listed, x.used)) }

// whole reports that the last version is there, as far as anything can tell. One
// that is missing before it brings no grant back.
func (x standing) whole() bool {
	return !x.unlisted && (x.last() == 0 || slices.Contains(x.files, x.last()))
}

func (x standing) loss(study refs.Study) *jobs.Loss {
	out := lossOf(study)
	out.Last = x.last()
	if x.unlisted {
		out.List = latestFile
	}
	for i := 1; i <= out.Last; i++ {
		if !slices.Contains(x.files, i) {
			out.Missing = append(out.Missing, i)
		}
	}
	return out
}

func lossOf(study refs.Study) *jobs.Loss {
	kind := "真实"
	if study.Synthetic {
		kind = "合成"
	}
	return &jobs.Loss{Of: "研究 " + study.ID + "（" + kind + "）的策略", Dir: "policy/" + study.Dir()}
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
	uses, e := s.Uses() // before the versions, as no work goes by one that is not there
	if e != nil {
		return x, e
	}
	last, damaged := latest(s)
	mine, unfinished := study.Dir(), refs.Study{ID: m.Policy.Study, Synthetic: m.Policy.Synthetic == jobs.Synthetic}.Dir()
	most := func(dir string) int { return slices.Max(append([]int{0}, uses.Policies[dir]...)) }
	x.listed, x.used, x.unlisted = last[mine], most(mine), damaged != nil
	if old := most(study.ID); old > x.used {
		// Work that does not say the kind went by a version of one of the two.
		theirs := refs.Study{ID: study.ID, Synthetic: !study.Synthetic}.Dir()
		versions, e := versionsIn(s, theirs)
		if e != nil {
			return x, e
		}
		if old > slices.Max(append(versions, last[theirs])) {
			x.used = old
		}
	}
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
		for dir := range uses.Policies { // nor if a version that work went by is gone
			if dir == "" {
				continue // no study at all
			}
			there := []int{0}
			for _, name := range []string{dir, versionfs.StudyName(dir, false), versionfs.StudyName(dir, true)} {
				versions, e := versionsIn(s, name)
				if e != nil {
					return x, e
				}
				there = append(there, versions...)
			}
			x.unlisted = x.unlisted || most(dir) > slices.Max(there)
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

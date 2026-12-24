package jobs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Loss says which versions of a policy or of the limits are gone. No program goes
// on from an older one. The researcher does, by publishing what comes after Last,
// and the new version keeps this.
type Loss struct {
	Of      string   `json:"-"`
	Dir     string   `json:"-"`
	Last    int      `json:"last"` // the highest number that anything knows of
	Missing []int    `json:"missing,omitempty"`
	List    string   `json:"list,omitempty"`        // cannot say what the last one was
	Unread  []string `json:"unread_jobs,omitempty"` // may know of a later one
}

func (l *Loss) Error() string {
	why := []string{}
	if len(l.Missing) > 0 {
		numbers, files := []string{}, []string{}
		for _, n := range l.Missing {
			numbers, files = append(numbers, fmt.Sprint(n)), append(files, fmt.Sprintf("%s/v%d.json", l.Dir, n))
		}
		why = append(why, fmt.Sprintf("第 %s 版遗失或读不懂（%s）", strings.Join(numbers, "、"), strings.Join(files, "、")))
	}
	if l.List != "" && l.Last > 0 {
		why = append(why, fmt.Sprintf("%s 遗失、读不懂或已过时，第 %d 版之后可能还有", l.List, l.Last))
	} else if l.List != "" {
		why = append(why, l.List+" 遗失、读不懂或已过时，不知道发布过哪些版本")
	}
	if len(l.Unread) > 0 {
		why = append(why, fmt.Sprintf("有 %d 项工作读不出用过哪一版", len(l.Unread)))
	}
	return fmt.Sprintf("%v：%s，%s。要由研究者重新发布", ErrUnverified, l.Of, strings.Join(why, "；"))
}
func (l *Loss) Unwrap() error { return ErrUnverified }

// PolicyKnown finds the highest version of a policy that any work of a study was
// registered with, and the work that does not tell. What cannot be told apart from
// the work of the study counts.
func (s *Store) PolicyKnown(study refs.Study) (last int, unread []string, e error) {
	dirs, e := fs.ReadDir(s.Root.FS(), "jobs")
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return 0, nil, e
	}
	ours := Task{Study: study.ID, Synthetic: KindOf(study.Synthetic)}
	for _, d := range dirs {
		if !d.IsDir() || strings.HasPrefix(d.Name(), ".") || d.Name() == "conflicts" {
			continue
		}
		j, e := s.projection(d.Name())
		if e != nil {
			unread = append(unread, d.Name())
			continue
		}
		var t Task
		if s.load("tasks/"+j.TaskID+"/task.json", &t) == nil && t.Study != "" && (t.Study != study.ID || t.apart(ours)) {
			continue
		}
		last = max(last, j.PolicyVersion)
	}
	return last, unread, nil
}

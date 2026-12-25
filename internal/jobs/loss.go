package jobs

import (
	"fmt"
	"strings"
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
	Exempt  string   `json:"exempt,omitempty"`      // cannot say which work needs no commitment
	Unread  []string `json:"unread_jobs,omitempty"` // may know of a later one
	// Stopped is the work of the study that had not ended when it was published again.
	Stopped []string `json:"stopped_jobs,omitempty"`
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
	if l.Exempt != "" {
		why = append(why, l.Exempt+" 遗失或读不懂，不知道哪些工作在计量之前")
	}
	if len(l.Unread) > 0 {
		why = append(why, fmt.Sprintf("有 %d 项工作读不出用过哪一版（%s）", len(l.Unread), strings.Join(l.Unread, "、")))
	}
	return fmt.Sprintf("%v：%s，%s。要由研究者重新发布", ErrUnverified, l.Of, strings.Join(why, "；"))
}
func (l *Loss) Unwrap() error { return ErrUnverified }

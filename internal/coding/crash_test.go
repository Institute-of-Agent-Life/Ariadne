package coding

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// journey does everything that writes, one step after another. A step that was
// carried out before finds its result, so the whole can be repeated.
type journey struct {
	*lab
	dataset    refs.Ref
	definition refs.Ref
	set        refs.Ref
	suggestion refs.Ref
	last       int
}

func (j *journey) act(id string, list ...Action) error {
	e, err := j.Judge(study, me, JudgeRequest{id, j.dataset, &j.set, j.definition, list})
	if err == nil {
		j.last = e[0].Seq
	}
	return err
}

func (j *journey) judged(item, label string) Action {
	return Action{Type: JudgedEvent, Item: j.ids(item)[0], Labels: j.says(j.dataset, item, label)}
}

var steps = []func(*journey) error{
	func(j *journey) error {
		q := DefinitionRequest{Meaning: tone(), Examples: []Case{j.shows(j.dataset, "i00")}}
		q.RequestID = "define"
		o, err := j.SaveDefinition(study, me, q)
		j.definition = o.Ref
		return err
	},
	func(j *journey) error {
		q := SetRequest{Role: Check, Dataset: j.dataset, Selection: Selection{RandomN: 9, Time: anyTime}}
		q.RequestID = "draw"
		o, err := j.SaveSet(study, me, q)
		j.set = o.Ref
		return err
	},
	func(j *journey) error {
		o, err := j.SealSet(study, me, Named{"seal", j.set.ID, j.set.SHA256})
		j.set = o.Ref
		return err
	},
	func(j *journey) error {
		q := DefinitionRequest{Meaning: tone(), Examples: []Case{j.shows(j.dataset, "i01")}, AcceptBurn: true}
		q.RequestID = "burn"
		_, err := j.SaveDefinition(study, me, q)
		return err
	},
	func(j *journey) error {
		_, err := j.OpenSet(study, me, Named{"open", j.set.ID, j.set.SHA256})
		return err
	},
	func(j *journey) error {
		return j.act("judge", j.judged("i02", "good"), j.judged("i03", "bad"), j.judged("i04", "slow"))
	},
	func(j *journey) error {
		return j.SetMode(study, me, ModeRequest{"mode", j.set, j.last, Mode{ResearcherFirst, 2, PerGroup}})
	},
	func(j *journey) error {
		q := SuggestionRequest{RequestID: "suggest", Tool: SuggestLabel, Dataset: j.dataset, Set: &j.set, Definition: j.definition}
		for _, i := range []string{"i02", "i05"} {
			q.Proposals = append(q.Proposals, Proposal{Item: j.ids(i)[0], Labels: j.says(j.dataset, i, "bad"), Confidence: "0.9", Reason: "慢", Quote: j.item(j.dataset, i).Text})
		}
		o, err := j.Submit(study, bot, j.grant(j.dataset, &j.set, "i02", "i05"), q)
		j.suggestion = o.Ref
		return err
	},
	func(j *journey) error {
		_, err := j.Open(study, me, OpenRequest{"look", &j.set, j.suggestion, j.ids("i02")[0]})
		return err
	},
	func(j *journey) error {
		return j.act("return", Action{Type: ReturnedEvent, Item: j.ids("i03")[0], Prev: j.last, Reason: "再看"})
	},
}

// around is a workspace whose dataset is there.
func around(t testing.TB, dir string) *journey {
	l := open(t, dir)
	l.seed = func() uint64 { return 7 }
	j := &journey{lab: l}
	l.read(func(r *Reader) error {
		ids, err := r.IDs("dataset")
		must(t, err)
		o, err := r.Latest("dataset", ids[0])
		j.dataset = o.Ref
		return err
	})
	l.learn(j.dataset)
	return j
}

var clock = regexp.MustCompile(`"at":"[^"]*"`)

// stands is all that a reader finds, without the times.
func (j *journey) stands() string {
	j.t.Helper()
	var out []any
	j.read(func(r *Reader) error {
		out = nil
		sets, err := r.Sets()
		must(j.t, err)
		log, err := r.Log(j.dataset)
		must(j.t, err)
		cards, err := r.Cards(j.dataset)
		must(j.t, err)
		definitions, err := r.IDs("definition")
		must(j.t, err)
		out = append(out, sets, log, cards, definitions)
		for _, x := range sets {
			for _, id := range definitions {
				o, err := r.Latest("definition", id)
				must(j.t, err)
				if x.State != Drafted && x.Details != nil {
					p, err := r.Progress(x.Ref, o.Ref)
					must(j.t, err)
					out = append(out, p)
				}
			}
		}
		return nil
	})
	return clock.ReplaceAllString(string(body(out)), "")
}

func TestCrash(t *testing.T) {
	if dir := os.Getenv("CODING_DIR"); dir != "" {
		j := around(t, dir)
		n, err := strconv.Atoi(os.Getenv("CODING_STEP"))
		must(t, err)
		for _, step := range steps[:n] {
			must(t, step(j))
		}
		j.Journal.Fault = func(at string) {
			if at == os.Getenv("CODING_AT") {
				json.NewEncoder(os.Stdout).Encode(at)
				io.Copy(io.Discard, os.Stdin) // with the lock held, until the parent kills
				os.Exit(3)
			}
		}
		must(t, steps[n](j))
		json.NewEncoder(os.Stdout).Encode("done")
		os.Exit(0)
	}
	t.Parallel()
	start := fresh(t)
	start.data(spread(10, "", nothing))
	copied := func(t testing.TB) string {
		dir := t.TempDir()
		must(t, os.CopyFS(dir, os.DirFS(start.dir)))
		return dir
	}
	whole := around(t, copied(t))
	want, sealed := []string{}, [][]string{} // before each step, and after the last
	note := func() {
		list, err := filepath.Glob(whole.dir + "/coding/*/sealed/*")
		must(t, err)
		for i := range list {
			list[i] = filepath.Base(list[i])
		}
		want, sealed = append(want, whole.stands()), append(sealed, list)
	}
	note()
	for _, step := range steps {
		must(t, step(whole))
		note()
	}
	files := func(dir string) map[string]string {
		out := map[string]string{}
		for name, content := range tree(t, dir) {
			if strings.HasPrefix(name, "coding/") && !strings.Contains(name, ".tmp-") {
				out[name] = clock.ReplaceAllString(content, "")
			}
		}
		return out
	}
	complete := files(whole.dir)

	reached := map[string]int{}
	for n := range steps {
		for _, at := range []string{"sealed-writing", "sealed-before-rename", "sealed-published", "prepared", "marked", "committed", "first-output", "outputs", "published"} {
			dir := copied(t)
			if !kill(t, dir, at, n) {
				continue
			}
			reached[at]++
			j := around(t, dir)
			now := n
			if slices.Contains([]string{"committed", "first-output", "outputs", "published"}, at) {
				now++ // whoever comes next finishes it
			}
			if got := j.stands(); got != want[now] {
				t.Fatalf("step %d at %s is\n%s\nwant\n%s", n, at, got, want[now])
			}
			// Only in this test is the salt the same each time, so the next attempt
			// would meet the file that nothing names.
			if strings.HasPrefix(at, "sealed-") || at == "prepared" || at == "marked" {
				left, err := filepath.Glob(dir + "/coding/*/sealed/*")
				must(t, err)
				for _, name := range left {
					if !slices.Contains(sealed[n], filepath.Base(name)) {
						must(t, os.Remove(name))
					}
				}
			}
			for _, step := range steps {
				must(t, step(j))
			}
			if got := j.stands(); got != want[len(steps)] {
				t.Fatalf("step %d at %s ends as\n%s\nwant\n%s", n, at, got, want[len(steps)])
			}
			equal(t, files(dir), complete)
		}
	}
	equal(t, reached, map[string]int{"sealed-writing": 4, "sealed-before-rename": 4, "sealed-published": 4, "prepared": 10, "marked": 10, "committed": 10, "first-output": 10, "outputs": 10, "published": 10})
}

// kill runs one step in another process and ends that process at a point. It
// says whether the step comes to that point.
func kill(t *testing.T, dir, at string, step int) bool {
	t.Helper()
	bin, err := os.Executable()
	must(t, err)
	c := exec.Command(bin, "-test.run=^TestCrash$")
	c.Env = append(os.Environ(), "CODING_DIR="+dir, "CODING_AT="+at, "CODING_STEP="+strconv.Itoa(step))
	c.Stderr = os.Stderr
	in, err := c.StdinPipe()
	must(t, err)
	defer in.Close()
	out, err := c.StdoutPipe()
	must(t, err)
	must(t, c.Start())
	var got string
	if err = json.NewDecoder(out).Decode(&got); err != nil || got != at && got != "done" {
		c.Process.Kill()
		c.Wait()
		t.Fatal("did not reach", step, at, got, err)
	}
	if got == "done" {
		must(t, c.Wait())
		return false
	}
	must(t, c.Process.Signal(syscall.SIGKILL))
	if c.Wait() == nil || c.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatal("not killed")
	}
	return true
}

package bundle

import (
	"bytes"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// A discussion goes along with a handoff as its task does, also a message that was
// never sent and has no task. That of the study of the same name does not, and what
// the core noted about its requests stays here. A share has none of it.
func discussionsTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	root, e := os.OpenRoot(w)
	t04.Must(t, e)
	defer root.Close()
	s := &jobs.Store{Root: root}
	const words, foreign, secret = "只在讨论里说的话", "另一个研究里说的话", "只在策略里的句子"
	message := func(task, id, run string, synthetic bool, text string) object {
		return object{"schema": "ariadne.discussion-message/v1", "request_id": id, "task_id": task, "message_id": id, "text": text, "study": object{"id": "t04", "synthetic": synthetic},
			"pos": object{"place": object{"run": run}, "discussion": object{"task_id": task, "message_id": id}}, "materials": 1, "request": object{"question": text}}
	}
	materials := func(task, run string) object {
		return object{"schema": "ariadne.materials/v1", "task_id": task, "version": 1, "items": []object{{"kind": "coefficient", "id": "x", "run": run, "content": words}, {"kind": "excerpt", "id": "p1", "run": "", "content": words}}}
	}
	for task, x := range map[string]struct {
		run       string
		synthetic bool
		text      string
	}{"agent-ours": {f.Derived, true, words}, "agent-theirs": {f.TwinDerived, false, foreign}} {
		t04.Must(t, s.Locked(func() error {
			return s.Task(jobs.Task{ID: task, Study: "t04", Synthetic: jobs.KindOf(x.synthetic), Branch: "base", Goal: "核對", Channel: "talk", By: "tester"})
		}))
		t04.Write(t, w+"/discussions/requests/"+task+".json", t04.JSON(t, message(task, task, x.run, x.synthetic, x.text)))
		t04.Write(t, w+"/discussions/requests/unsent-"+task+".json", t04.JSON(t, message("agent-never", "unsent-"+task, x.run, x.synthetic, x.text)))
		t04.Write(t, w+"/discussions/"+task+"/messages/m1.json", t04.JSON(t, message(task, "m1", x.run, x.synthetic, x.text)))
		t04.Write(t, w+"/discussions/"+task+"/materials/v1.json", t04.JSON(t, materials(task, x.run)))
	}
	t04.Write(t, w+"/core-requests/r1.json", t04.JSON(t, object{"what": "POST /v1/policy/t04", "answer": object{"note": secret}}))

	file, a := emit(t, f.Runs, w, q, "talks")
	ours := []string{"discussions/agent-ours/materials/v1.json", "discussions/agent-ours/messages/m1.json", "discussions/requests/agent-ours.json", "discussions/requests/unsent-agent-ours.json"}
	var got []string
	for _, it := range a.m.Items {
		if strings.HasPrefix(it.Path, "workspace/discussions/") {
			if it.Class != Discussion || it.Decision != Include || !bytes.Equal(a.members[it.Path], t04.Read(t, w+strings.TrimPrefix(it.Path, "workspace"))) {
				t.Fatalf("%+v", it)
			}
			got = append(got, strings.TrimPrefix(it.Path, "workspace/"))
		}
	}
	if !slices.Equal(got, ours) {
		t.Fatal(got)
	}
	if !slices.ContainsFunc(a.m.Items, func(it Item) bool {
		return it.Path == "workspace/core-requests/r1.json" && it.Class == Registration && it.Decision == Withhold && it.Reason == NotTransferable
	}) {
		t.Fatal("the request of the core is not listed as withheld")
	}
	holds := func(a *archive, text string) bool {
		return slices.ContainsFunc(slices.Collect(maps.Values(a.members)), func(b []byte) bool { return bytes.Contains(b, []byte(text)) })
	}
	if holds(a, foreign) || holds(a, secret) {
		t.Fatal("something of somebody else went along")
	}
	target := t.TempDir() + "/received"
	_, e = Open(file, target)
	t04.Must(t, e)
	if !bytes.Contains(t04.Read(t, target+"/workspace/"+ours[1]), []byte(words)) {
		t.Fatal("the discussion did not arrive")
	}

	_, a = emit(t, f.Runs, w, sharing(0), "public")
	if holds(a, words) || holds(a, secret) || holds(a, "agent-ours") {
		t.Fatal("a share tells about a discussion")
	}
	// Other words in it change nothing that is public.
	said := t04.Read(t, w+"/"+ours[1])
	t04.Write(t, w+"/"+ours[1], bytes.ReplaceAll(said, []byte(words), []byte("完全不同的一句話")))
	_, again := emit(t, f.Runs, w, sharing(0), "public-again")
	t04.Write(t, w+"/"+ours[1], said)
	if again.m.PreviewSHA256 != a.m.PreviewSHA256 || !reflect.DeepEqual(again.members, a.members) {
		t.Fatal("a share depends on what was said")
	}
	share := sharing(0)
	share.Question = "關於" + words
	_, e = Preview(f.Runs, w, share)
	refused(t, e, Restricted, "question")

	t.Run("mixed", func(t *testing.T) {
		defer edit(t, w+"/"+ours[1], func(v object) { v["pos"].(object)["place"].(object)["run"] = f.TwinDerived })()
		_, e := Preview(f.Runs, w, q)
		refused(t, e, Shared, "workspace/"+ours[1])
	})
	t.Run("damaged", func(t *testing.T) {
		defer edit(t, w+"/"+ours[0], func(v object) { v["schema"] = "other" })()
		_, e := Preview(f.Runs, w, q)
		refused(t, e, Unclassified, "workspace/"+ours[0])
	})
}

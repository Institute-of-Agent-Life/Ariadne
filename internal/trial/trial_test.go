package trial

import (
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func TestPair(t *testing.T) {
	t.Parallel()
	var sessions []Session
	for _, id := range []string{"old40", "new40", "new-first", "old-last", "peer-old", "peer-new", "repeat-1", "repeat-2", "task-old", "task-new", "unpaired", "unfinished"} {
		s := Session{ID: id, End: &End{}}
		study.Load(t, "sessions/"+id+"/start", &s.Start)
		study.Load(t, "sessions/"+id+"/end", s.End)
		sessions = append(sessions, s)
	}
	v := Summarize(sessions)
	if len(v.Pairs) != 2 || v.Sessions["new40"].Human != 50 || v.Sessions["new40"].Waiting != 7 || v.Sessions["old40"].Human != 40 {
		t.Fatal(v)
	}
	if !v.OrderBalanced || !v.PositionBalanced || v.Pairs[1].Delta != 10 || v.Sessions["new40"].ErrorsFound != 1 || v.Sessions["new40"].Elapsed != 57 {
		t.Fatal("pair or balance", v.Pairs)
	}
	for _, id := range []string{"peer-old", "peer-new", "repeat-1", "repeat-2", "task-old", "task-new", "unpaired", "unfinished"} {
		if v.Sessions[id].Excluded == "" {
			t.Fatal("counted", id)
		}
	}
	t.Log(string(t04.JSON(t, v.Pairs)))
	sessions[1].Start.Difficulty++
	if len(Summarize(sessions).Pairs) != 1 {
		t.Fatal("difficulty mismatch paired")
	}
}

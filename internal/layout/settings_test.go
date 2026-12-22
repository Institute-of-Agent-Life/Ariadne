package layout

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func set(id string, study *Study, base int, v Settings, remove ...string) SetSettings {
	w := SetSettings{RequestID: id, Target: "researcher", Study: study, BaseVersion: base, Set: v, Remove: append([]string{}, remove...)}
	if study != nil {
		w.Target = "study"
	}
	return w
}
func effective(t *testing.T, s *Store, study Study) Effective {
	t.Helper()
	e, err := s.Settings(study)
	must(t, err)
	return e
}

// R01.55, R01.57 and R01.71
func TestSettingLayers(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	const compare, read = "compare_tables/difficulty", "read_source/after_decision"
	if e := effective(t, s, jia); !reflect.DeepEqual(e.Settings, defaults()) || e.Researcher.Version+e.Study.Version != 0 {
		t.Fatalf("defaults %+v", e)
	}
	apply := func(w SetSettings) {
		t.Helper()
		l, err := s.Set(w)
		must(t, err)
		if l.Version != w.BaseVersion+1 {
			t.Fatal("version", l.Version)
		}
	}
	apply(set("r1", nil, 0, Settings{Preview: "after_idle", IdleSeconds: 8, Scenarios: map[string]string{compare: "off", read: "off"}}))
	apply(set("s1", &jia, 0, Settings{Preview: "immediate", Scenarios: map[string]string{compare: "allow"}, Quiet: []Quiet{{"source", "read"}}}))
	e := effective(t, s, jia)
	if e.Settings.Preview != "immediate" || e.Settings.IdleSeconds != 8 || e.Settings.Scenarios[compare] != "allow" || e.Settings.Scenarios[read] != "off" || len(e.Settings.Quiet) != 1 ||
		e.Settings.Allow.Mode != "default" {
		t.Fatalf("study over researcher %+v", e.Settings)
	}
	if other := effective(t, s, Study{"yi", true}).Settings; other.Preview != "after_idle" || other.Scenarios[compare] != "off" || len(other.Quiet) != 0 {
		t.Fatalf("another study %+v", other)
	}
	// An empty list is a statement of its own.
	apply(set("r2", nil, 1, Settings{Quiet: []Quiet{{"table", "compare"}}}))
	apply(set("s2", &jia, 1, Settings{Quiet: []Quiet{}}))
	if e = effective(t, s, jia); len(e.Settings.Quiet) != 0 {
		t.Fatal("empty override", e.Settings.Quiet)
	}
	apply(set("s3", &jia, 2, Settings{}, "preview", "quiet", "scenarios."+compare))
	e = effective(t, s, jia)
	if e.Settings.Preview != "after_idle" || e.Settings.Scenarios[compare] != "off" || !reflect.DeepEqual(e.Settings.Quiet, []Quiet{{"table", "compare"}}) || e.Study.Version != 3 {
		t.Fatalf("removed override %+v", e)
	}
	apply(set("r3", nil, 2, Settings{}, "scenarios."+compare, "allow", "idle_seconds"))
	if e = effective(t, s, jia); e.Settings.Scenarios[compare] != "" || e.Settings.Scenarios[read] != "off" || e.Settings.IdleSeconds != 5 {
		t.Fatalf("back to the default %+v", e.Settings)
	}
}

func TestSettingConflicts(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	yi := Study{"yi", true}
	// Two studies change the researcher's own layer from the same base.
	var wait sync.WaitGroup
	errs := make([]error, 2)
	for i, v := range []string{"immediate", "after_send"} {
		wait.Go(func() { _, errs[i] = s.Set(set("r-"+v, nil, 0, Settings{Preview: v})) })
	}
	wait.Wait()
	if errs[0] != nil {
		errs[0], errs[1] = errs[1], errs[0]
	}
	must(t, errs[0])
	won := collision(t, errs[1]).(Layer)
	if won.Version != 1 || won.Settings.Preview != effective(t, s, yi).Settings.Preview {
		t.Fatalf("latest %+v", won)
	}
	w := set("same", &jia, 0, Settings{Preview: "icon"})
	first, err := s.Set(w)
	must(t, err)
	_, err = s.Set(set("later", &jia, 1, Settings{Preview: "immediate"}))
	must(t, err)
	if again, err := s.Set(w); err != nil || !reflect.DeepEqual(first, again) {
		t.Fatal("retry", again, err)
	}
	// A window may send it again after it has learnt of a newer version.
	w.BaseVersion = 2
	if again, err := s.Set(w); err != nil || !reflect.DeepEqual(first, again) {
		t.Fatal("retry on a newer base", again, err)
	}
	w.Set.Preview = "after_send"
	_, err = s.Set(w)
	if collision(t, err).(Layer).Version != 2 {
		t.Fatal("latest")
	}
	if effective(t, s, jia).Researcher.Version != 1 {
		t.Fatal("a study write reached the researcher layer")
	}
}

func TestRefusesBadSettings(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	for name, w := range map[string]SetSettings{
		"preview":         set("r", nil, 0, Settings{Preview: "always"}),
		"allow mode":      set("r", nil, 0, Settings{Allow: &Allow{"never", nil}}),
		"allow a pause":   set("r", nil, 0, Settings{Allow: &Allow{"only", []string{"after_pause"}}}),
		"scenario":        set("r", nil, 0, Settings{Scenarios: map[string]string{"typing/after_pause": "allow"}}),
		"scenario value":  set("r", nil, 0, Settings{Scenarios: map[string]string{"browse/difficulty": "on"}}),
		"quiet":           set("r", nil, 0, Settings{Quiet: []Quiet{{"", "read"}}}),
		"idle":            set("r", nil, 0, Settings{IdleSeconds: -1}),
		"remove":          set("r", &jia, 0, Settings{}, "draft"),
		"study missing":   {RequestID: "r", Target: "study", Remove: []string{}},
		"study not asked": {RequestID: "r", Target: "researcher", Study: &jia, Remove: []string{}},
		"target":          {RequestID: "r", Target: "everyone", Remove: []string{}},
	} {
		if _, err := s.Set(w); err == nil {
			t.Errorf("accepted %s", name)
		} else {
			refused(t, err)
		}
	}
	_, err := Parse[SetSettings]([]byte(`{"request_id":"r","target":"study","study":{"id":"jia"},"base_version":0,"set":{},"remove":[]}`))
	refused(t, err)
}

func TestStoredSettings(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	for name, x := range map[string]struct{ body, file string }{
		"researcher": {`{"request_id":"a","target":"researcher","base_version":0,"set":{"preview":"after_idle","idle_seconds":5},"remove":[]}`, "_researcher"},
		"study":      {`{"request_id":"b","target":"study","study":{"id":"jia","synthetic":true},"base_version":0,"set":{"quiet":[{"surface":"source","activity":"read"}]},"remove":[]}`, "jia@synthetic"},
	} {
		w, err := Parse[SetSettings]([]byte(x.body))
		must(t, err)
		_, err = s.Set(w)
		must(t, err)
		raw, err := os.ReadFile(filepath.Join(s.Workspace, "layouts", x.file, "settings/v1.json"))
		must(t, err)
		var got, want map[string]any
		must(t, json.Unmarshal(raw, &got))
		must(t, json.Unmarshal([]byte(x.body), &want))
		delete(got, "at")
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s stored %s", name, raw)
		}
	}
	// A change that lies in the folder of another study does not count there.
	from, to := filepath.Join(s.Workspace, "layouts/jia@synthetic/settings"), filepath.Join(s.Workspace, "layouts/jia@real/settings")
	must(t, os.CopyFS(to, os.DirFS(from)))
	if _, err := s.Settings(real); !errors.Is(err, ErrDamaged) {
		t.Fatal("took the settings of another study", err)
	}
}

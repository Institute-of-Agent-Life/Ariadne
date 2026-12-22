package baseline

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
)

func (s *session) snapshot() *Refusal {
	var unreadable, mismatch []string
	copySource := func(p, prefix string) (Snapshot, bool) {
		target := prefix + p
		resolved, err := sourcePath(s.source, p)
		var snap Snapshot
		if err == nil {
			snap, _, err = transfer(s.source, resolved, &s.archive, target)
		}
		if err != nil {
			unreadable = append(unreadable, p)
			s.rec.Errors = append(s.rec.Errors, fmt.Sprintf("%s: %v", p, err))
			return snap, false
		}
		snap.Path = p
		s.originals[p] = snap.SHA256
		s.evidence[target] = snap.SHA256
		return snap, true
	}
	for _, f := range s.manifest.Files {
		snap, ok := copySource(f.Path, "evidence/files/")
		if !ok {
			continue
		}
		if snap.SHA256 != f.SHA256 {
			mismatch = append(mismatch, f.Path)
			s.rec.Errors = append(s.rec.Errors, fmt.Sprintf("%s: hash_mismatch (expected %s, got %s)", f.Path, f.SHA256, snap.SHA256))
		}
		file := FileRecord{Snapshot: snap, Role: f.Role, RowsReason: "輸入行數未登記"}
		if f.Rows != nil {
			file.Rows, file.RowsReason = countRows(s.archive.Root, "evidence/files/"+f.Path)
		}
		s.rec.Files = append(s.rec.Files, file)
	}
	ref := s.manifest.Reference
	paths := slices.Sorted(maps.Values(ref.Files))
	for _, p := range []*string{ref.SampleFile, ref.Image} {
		if p != nil {
			paths = append(paths, *p)
		}
	}
	for _, p := range paths {
		if snap, ok := copySource(p, "evidence/reference/"); ok {
			s.rec.ReferenceFiles = append(s.rec.ReferenceFiles, snap)
		}
	}
	if len(unreadable) > 0 {
		return &Refusal{"source_unreadable", "cannot copy registered sources", unreadable}
	}
	if len(mismatch) > 0 {
		return &Refusal{"hash_mismatch", "registered sha256 differs from copy", mismatch}
	}
	return nil
}

func countRows(root *os.Root, name string) (*int64, string) {
	f, _, err := openRegular(root, name)
	if err != nil {
		return nil, err.Error()
	}
	defer f.Close()
	reader := csv.NewReader(f)
	reader.ReuseRecord = true
	var rows int64
	if _, err = reader.Read(); err != nil {
		return nil, "CSV header: " + err.Error()
	}
	for {
		_, err = reader.Read()
		if err == io.EOF {
			return &rows, ""
		}
		if err != nil {
			return nil, err.Error()
		}
		rows++
	}
}

// Git hooks can pin a different repository or index even with git -C.
// Keep discovery settings and the caller's environment for other commands.
func gitProbeEnv(env []string) []string {
	clean := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR",
			"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_PREFIX":
			continue
		}
		clean = append(clean, entry)
	}
	return clean
}

// Query the index without taking an optional lock or refreshing it on disk.
func (s *session) recordGit() {
	if len(s.rec.Files) == 0 {
		return
	}
	env := append(gitProbeEnv(os.Environ()), "LC_ALL=C")
	git := func(args ...string) (string, error) {
		cmd := exec.Command("git", append([]string{"--no-optional-locks", "--literal-pathspecs", "-C", s.source.Name()}, args...)...)
		cmd.Env = env
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	inside, err := git("rev-parse", "--is-inside-work-tree")
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || !strings.Contains(string(exit.Stderr), "not a git repository") {
			s.rec.Errors = append(s.rec.Errors, "git rev-parse: "+err.Error())
			return
		}
	}
	if err != nil || inside != "true" {
		for i := range s.rec.Files {
			s.rec.Files[i].Git = "not_in_repo"
		}
		return
	}
	head, err := git("rev-parse", "--verify", "HEAD")
	if err != nil {
		s.rec.Errors = append(s.rec.Errors, "git HEAD: "+err.Error())
	}
	for i := range s.rec.Files {
		file := &s.rec.Files[i]
		file.HEAD = head
		state, err := git("status", "--porcelain=v1", "--ignored", "--untracked-files=all", "--", file.Path)
		if err != nil {
			s.rec.Errors = append(s.rec.Errors, "git status "+file.Path+": "+err.Error())
			continue
		}
		switch {
		case state == "":
			file.Git = "tracked_clean"
		case strings.HasPrefix(state, "??"):
			file.Git = "untracked"
		case strings.HasPrefix(state, "!!"):
			file.Git = "ignored"
		default:
			file.Git = "tracked_modified"
		}
	}
}

func (s *session) prepareWork() error {
	for _, f := range s.rec.Files {
		copied, _, err := transfer(s.archive.Root, "evidence/files/"+f.Path, &s.work, f.Path)
		if err != nil {
			return err
		}
		if copied.SHA256 != f.SHA256 {
			return fmt.Errorf("%s: evidence changed while copying", f.Path)
		}
		st, err := s.work.Lstat(f.Path)
		if err != nil {
			return err
		}
		s.expected[f.Path] = fingerprint{f.SHA256, st}
	}
	return nil
}

func change(p string, before, after fingerprint, err error) *Change {
	if err == nil && before.info != nil && !os.SameFile(before.info, after.info) {
		err = errors.New("file replaced")
	}
	if err == nil && before.hash == after.hash {
		return nil
	}
	c := &Change{Path: p, BeforeSHA256: before.hash, AfterSHA256: after.hash}
	if err != nil {
		c.Error = err.Error()
	}
	return c
}

func (s *session) recheck() []Change {
	diff := []Change{}
	for _, p := range slices.Sorted(maps.Keys(s.expected)) {
		_, current, err := transfer(s.work.Root, p, nil, "")
		if c := change(p, s.expected[p], current, err); c != nil {
			diff = append(diff, *c)
		}
	}
	return diff
}

func (s *session) undeclared(allowed []string) []string {
	extra := []string{}
	walkFiles(s.work.Root, func(p string, err error) {
		if err != nil && err != errMetadataDir {
			s.rec.Errors = append(s.rec.Errors, err.Error())
		}
		if _, ok := s.expected[p]; err != nil || !ok && !slices.Contains(allowed, p) {
			extra = append(extra, p)
		}
	})
	s.rec.UndeclaredFiles = append(s.rec.UndeclaredFiles, extra...)
	return extra
}

func (s *session) collect(step Step, rec *StepRecord) error {
	var errs []error
	for _, p := range step.products() {
		if filesystemMetadata(s.work.Root, p) {
			continue
		}
		target := "outputs/" + p
		snap := Snapshot{Path: p}
		var fp fingerprint
		var err error
		if step.Stdout == nil || p != *step.Stdout {
			err = syncProduct(s.work.Root, p)
		}
		if err == nil {
			snap, fp, err = transfer(s.work.Root, p, &s.archive, target)
		}
		out := Output{Snapshot: snap, Step: step.Name}
		if err != nil {
			out.Error = err.Error()
			errs = append(errs, fmt.Errorf("%s: %w", p, err))
		} else {
			s.expected[p] = fp
			s.evidence[target] = snap.SHA256
		}
		rec.Outputs = append(rec.Outputs, out)
		s.rec.Outputs = append(s.rec.Outputs, out)
	}
	return errors.Join(errs...)
}

func (s *session) verify() {
	r := s.rec
	for _, p := range slices.Sorted(maps.Keys(s.originals)) {
		name, err := sourcePath(s.source, p)
		var fp fingerprint
		if err == nil {
			_, fp, err = transfer(s.source, name, nil, "")
		}
		if c := change(p, fingerprint{hash: s.originals[p]}, fp, err); c != nil {
			r.OriginalsUnchanged = append(r.OriginalsUnchanged, *c)
		}
	}
	// Include actual bytes in inventory, even when they differ from the
	// snapshot. Missing or unreadable files have no current digest.
	seen := map[string]bool{}
	walkFiles(s.archive.Root, func(p string, err error) {
		seen[p] = true
		var fp fingerprint
		if err == nil {
			_, fp, err = transfer(s.archive.Root, p, nil, "")
		}
		if err == nil {
			r.Inventory = append(r.Inventory, Entry{p, fp.hash})
		}
		before, known := s.evidence[p]
		if !known && err == nil {
			// A failed copy may leave a partial file, which still belongs in inventory.
			if r.Status == "refused" || r.Status == "failed" {
				return
			}
			err = errors.New("unexpected file")
		}
		if c := change(p, fingerprint{hash: before}, fp, err); c != nil {
			r.EvidenceChanged = append(r.EvidenceChanged, *c)
		}
	})
	for _, p := range slices.Sorted(maps.Keys(s.evidence)) {
		if !seen[p] {
			r.EvidenceChanged = append(r.EvidenceChanged, Change{Path: p, BeforeSHA256: s.evidence[p], Error: "missing"})
		}
	}
	if len(r.EvidenceChanged) > 0 {
		r.Status = "failed"
	}
}

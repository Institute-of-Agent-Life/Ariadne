package baseline

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"time"
)

// Hooks are scoped to a single invocation; the CLI always uses a zero runner.
type runner struct {
	control *Control
	// simulated is set by the one entry for manifests that carry the mark.
	simulated bool
	// admit lets a manifest with a mark run. Without it, none may.
	admit          func(manifest []byte, study *os.Root) (*Manifest, error)
	beforeCreate   func(*os.Root, string)
	beforeOriginal func(*os.Root)
	writeReceipt   func(*os.File, []byte) (int, error)
	syncReceipt    func(*os.File) error
}

type session struct {
	runner
	rec           *Record
	manifest      Manifest
	source        *os.Root
	archive, work destination
	programs      map[string]string
	evidence      map[string]string
	originals     map[string]string
	expected      map[string]fingerprint
}

func Run(manifest, runs string) (string, int, error) { return (runner{}).run(manifest, runs) }

// RunDerived binds the exact bytes about to run to a durable dispatcher
// reservation. No run directory or ledger is opened before this check.
func RunDerived(manifest, runs string, reserve func(*Derivation, string) error, control ...*Control) (string, int, error) {
	if reserve == nil {
		return "", 2, errDerived
	}
	r := runner{admit: func(b []byte, study *os.Root) (*Manifest, error) {
		m, digest, err := decode(b)
		if err != nil || m.Derivation == nil || m.Derivation.Mode != "run" || m.Confirmation == nil || m.Confirmation.Digest != digest || validate(&m, study) != nil {
			return nil, errDerived
		}
		return &m, reserve(m.Derivation, hashBytes(b))
	}}
	if len(control) > 0 {
		r.control = control[0]
	}
	return r.run(manifest, runs)
}

var errDerived = errors.New("派生运行只能通过 ariadne branch 执行，不能使用 baseline run、compare 或 accept")

// ErrSimulated keeps runs on generated data out of everything that is formal.
var ErrSimulated = errors.New("这是模拟运行，只能由模拟执行和读取，不能当作正式结果")

// RunSimulated is the only way to run a manifest that is marked as a simulation.
// Check receives the mark with the digest of the exact bytes about to run. A
// control is required, since a simulation starts more processes than anyone can
// clean up by hand.
func RunSimulated(manifest, runs string, check func(*Simulation, string) error, control *Control) (string, int, error) {
	if check == nil || control == nil {
		return "", 2, ErrSimulated
	}
	r := runner{control: control, simulated: true, admit: func(b []byte, study *os.Root) (*Manifest, error) {
		m, _, err := decode(b)
		if err != nil {
			return nil, err
		}
		if m.Simulated == nil {
			return nil, ErrSimulated
		}
		if p := validate(&m, study); p != nil {
			return nil, errors.New(p.Reason)
		}
		return &m, check(m.Simulated, hashBytes(b))
	}}
	return r.run(manifest, runs)
}

// formal refuses a derivation by name, whatever it holds.
func formal(manifest []byte) error {
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(manifest, &fields)
	if _, ok := fields["derivation"]; ok {
		return errDerived
	}
	return nil
}

func stamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func newRecord(id, root string, b []byte) *Record {
	env := map[string]string{}
	for _, k := range []string{"PATH", "LANG", "LC_ALL", "R_LIBS", "R_LIBS_USER", "PYTHONPATH"} {
		env[k] = os.Getenv(k)
	}
	version := runtime.Version()
	if info, ok := debug.ReadBuildInfo(); ok {
		version += " " + info.Main.Path + " " + info.Main.Version
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" || setting.Key == "vcs.modified" {
				version += " " + setting.Key + "=" + setting.Value
			}
		}
	}
	return &Record{
		Schema: "ariadne.run/v1", RunID: id, ManifestSHA256: hashBytes(b),
		StartedAt: stamp(), Root: root, Environment: env,
		Host:  Host{runtime.GOOS, runtime.GOARCH, version},
		Files: []FileRecord{}, ReferenceFiles: []Snapshot{}, EnvProbes: []ProbeRecord{},
		Steps: []StepRecord{}, Outputs: []Output{}, OriginalsUnchanged: []Change{},
		EvidenceChanged: []Change{}, UndeclaredFiles: []string{}, Inventory: []Entry{},
	}
}

func (r runner) run(filename, runs string) (string, int, error) {
	source, name, err := manifestLocation(filename)
	if err != nil {
		return "", 2, err
	}
	defer source.Close()
	b, err := readManifest(source, name)
	if err != nil {
		return "", 2, err
	}
	// The mark is settled first, before a reservation or a folder is made.
	if r.simulated != (len(marks(b)) > 0) {
		return "", 2, ErrSimulated
	}
	admitted := &Manifest{}
	if r.admit == nil {
		err = formal(b)
	} else {
		admitted, err = r.admit(b, source)
	}
	if err != nil {
		return "", 2, err
	}
	parent, err := openRuns(runs, source)
	if err != nil {
		return "", 2, err
	}
	defer parent.Close()
	ledger, err := openLedger(parent, true)
	if err != nil {
		return "", 2, err
	}
	defer ledger.Close()
	id := time.Now().UTC().Format("20060102T150405.000000000Z") + "-" + rand.Text()
	tmp, work := ".tmp-"+id, ".work-"+id
	if err = parent.Mkdir(tmp, 0700); err != nil {
		return "", 2, err
	}
	archive, err := parent.OpenRoot(tmp)
	if err != nil {
		return "", 2, err
	}
	defer archive.Close()
	rec := newRecord(id, source.Name(), b)
	rec.Derivation, rec.Simulated = admitted.Derivation, admitted.Simulated
	s := session{
		runner: r, rec: rec, source: source, archive: destination{archive, r.beforeCreate},
		evidence:  map[string]string{"manifest.json": rec.ManifestSHA256},
		originals: map[string]string{}, expected: map[string]fingerprint{}, programs: map[string]string{},
	}
	if err = s.archive.write("manifest.json", b); err != nil {
		return "", 2, err
	}
	if err = parent.Mkdir(work, 0700); err == nil {
		s.work.Root, err = parent.OpenRoot(work)
		if err == nil {
			s.work.beforeCreate = r.beforeCreate
			s.execute(b)
			if err = checkDirectory(parent, work, s.work.Root); err == nil {
				err = parent.RemoveAll(work)
			}
			err = errors.Join(err, s.work.Close())
		}
	}
	if err != nil {
		s.fail(err)
	}
	s.verify()
	rec.EndedAt = stamp()
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return "", 2, err
	}
	data = append(data, '\n')
	if err = s.archive.write("run.json", data); err != nil {
		return "", 2, err
	}
	receipt := rec.receipt(hashBytes(data))
	if err = r.appendReceipt(parent, ledger, receipt); err != nil {
		return "", 2, fmt.Errorf("receipt: %w", err)
	}
	if err = checkDirectory(parent, tmp, archive); err != nil {
		return "", 2, err
	}
	if _, err = parent.Lstat(id); !errors.Is(err, os.ErrNotExist) {
		return "", 2, fmt.Errorf("cannot publish %s: destination unavailable", id)
	}
	if err = parent.Rename(tmp, id); err != nil {
		return "", 2, err
	}
	code := 1
	switch rec.Status {
	case "succeeded", "not_run":
		code = 0
	case "refused":
		code = 2
	}
	return fmt.Sprintf("run %s sha256 %s", id, receipt.RunJSONSHA256), code, nil
}

func checkDirectory(parent *os.Root, name string, dir *os.Root) error {
	info, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	original, err := dir.Stat(".")
	if err != nil {
		return err
	}
	if !info.IsDir() || !os.SameFile(info, original) {
		return fmt.Errorf("%s: directory replaced", name)
	}
	return nil
}

func (s *session) fail(err error) {
	s.rec.Status = "failed"
	s.rec.Errors = append(s.rec.Errors, err.Error())
}

func (s *session) execute(b []byte) {
	m, _, err := decode(b)
	var refusal *Refusal
	if err != nil {
		refusal = invalid(err.Error())
	} else {
		refusal = validate(&m, s.source)
	}
	s.manifest = m
	if refusal == nil {
		refusal = s.snapshot()
	}
	if refusal == nil {
		refusal = s.resolvePrograms()
	}
	if refusal != nil {
		s.rec.Refusal = refusal
		s.rec.Status = "refused"
		return
	}
	// Even the metadata query starts a process. Refused records contain
	// only the snapshots obtained without launching any external command.
	s.recordGit()
	if err = s.prepareWork(); err != nil {
		s.fail(err)
		return
	}
	s.rec.Status = "succeeded"
	for _, probe := range m.EnvProbes {
		if err = s.probe(probe); err != nil {
			s.fail(err)
			return
		}
	}
	if len(m.Steps) == 0 {
		s.rec.Status = "not_run"
		return
	}
	for _, step := range m.Steps {
		if !s.step(step) {
			return
		}
	}
}

func (s *session) resolvePrograms() *Refusal {
	var missing []string
	resolve := func(name string) {
		if _, ok := s.programs[name]; ok {
			return
		}
		program, err := exec.LookPath(name)
		if err != nil {
			missing = append(missing, name)
		}
		s.programs[name] = program
	}
	for _, p := range s.manifest.EnvProbes {
		resolve(p.Argv[0])
	}
	for _, step := range s.manifest.Steps {
		for _, argv := range step.Pipeline {
			resolve(argv[0])
		}
	}
	if len(missing) > 0 {
		return &Refusal{"missing_program", "executable not found", missing}
	}
	return nil
}

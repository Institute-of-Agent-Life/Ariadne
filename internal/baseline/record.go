package baseline

type Record struct {
	Derivation         *Derivation       `json:"derivation"`
	Simulated          *Simulation       `json:"simulated,omitempty"`
	Schema             string            `json:"schema"`
	RunID              string            `json:"run_id"`
	ManifestSHA256     string            `json:"manifest_sha256"`
	Status             string            `json:"status"`
	Refusal            *Refusal          `json:"refusal"`
	StartedAt          string            `json:"started_at"`
	EndedAt            string            `json:"ended_at"`
	Host               Host              `json:"host"`
	Root               string            `json:"root"`
	Environment        map[string]string `json:"environment"`
	Files              []FileRecord      `json:"files"`
	ReferenceFiles     []Snapshot        `json:"reference_files"`
	EnvProbes          []ProbeRecord     `json:"env_probes"`
	Steps              []StepRecord      `json:"steps"`
	Outputs            []Output          `json:"outputs"`
	OriginalsUnchanged []Change          `json:"originals_unchanged"`
	EvidenceChanged    []Change          `json:"evidence_changed"`
	UndeclaredFiles    []string          `json:"undeclared_files"`
	Inventory          []Entry           `json:"inventory"`
	Errors             []string          `json:"errors,omitempty"`
}

type Refusal struct {
	Kind   string   `json:"kind"`
	Reason string   `json:"reason"`
	Paths  []string `json:"paths"`
}

type Host struct {
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Ariadne string `json:"ariadne"`
}

type Snapshot struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type FileRecord struct {
	Snapshot
	Role       string `json:"role"`
	Rows       *int64 `json:"rows"`
	RowsReason string `json:"rows_reason,omitempty"`
	Git        string `json:"git,omitempty"`
	HEAD       string `json:"head,omitempty"`
}

type Entry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type Change struct {
	Path         string `json:"path"`
	BeforeSHA256 string `json:"before_sha256"`
	AfterSHA256  string `json:"after_sha256"`
	Error        string `json:"error,omitempty"`
}

type StageRecord struct {
	PID        int      `json:"pid,omitempty"`
	PGID       int      `json:"pgid,omitempty"`
	StartedAt  string   `json:"started_at,omitempty"`
	Argv       []string `json:"argv"`
	Program    string   `json:"program"`
	ExitCode   *int     `json:"exit_code"`
	Stderr     string   `json:"stderr"`
	DurationMS int64    `json:"duration_ms"`
	Error      string   `json:"error,omitempty"`
}

type ProbeRecord struct {
	StageRecord
	Name     string `json:"name"`
	TimedOut bool   `json:"timed_out"`
	Stdout   string `json:"stdout"`
}

type StepRecord struct {
	Name            string        `json:"name"`
	Role            string        `json:"role"`
	Workdir         string        `json:"workdir"`
	Previous        string        `json:"previous,omitempty"`
	Stages          []StageRecord `json:"stages"`
	Before          []Change      `json:"before"`
	After           []Change      `json:"after"`
	TimedOut        bool          `json:"timed_out"`
	DurationMS      int64         `json:"duration_ms"`
	Error           string        `json:"error,omitempty"`
	Outputs         []Output      `json:"outputs"`
	UndeclaredFiles []string      `json:"undeclared_files"`
}

type Output struct {
	Snapshot
	Step  string `json:"step"`
	Error string `json:"error,omitempty"`
}

func scriptHashes(r *Record) map[string]string {
	if r.Derivation == nil {
		return nil
	}
	var out map[string]string
	for _, f := range r.Files {
		if f.Role == "script" {
			if out == nil {
				out = map[string]string{}
			}
			out[f.Path] = f.SHA256
		}
	}
	return out
}

type runReceipt struct {
	Scripts        map[string]string `json:"scripts,omitempty"`
	Type           string            `json:"type"`
	RunID          string            `json:"run_id"`
	RunJSONSHA256  string            `json:"run_json_sha256"`
	ManifestSHA256 string            `json:"manifest_sha256"`
	Status         string            `json:"status"`
	EndedAt        string            `json:"ended_at"`
	Simulated      *Simulation       `json:"simulated,omitempty"`
}

func (r *Record) receipt(sha string) runReceipt {
	return runReceipt{scriptHashes(r), "run", r.RunID, sha, r.ManifestSHA256, r.Status, r.EndedAt, r.Simulated}
}

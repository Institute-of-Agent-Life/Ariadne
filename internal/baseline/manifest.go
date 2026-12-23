package baseline

// Manifest is the typed view. Confirmation uses the original JSON values,
// so that omitted keys, nulls and paths survive without normalization.
// Fields are required unless the manifest tag marks them optional or
// limits the requirement to one reference kind.
type Manifest struct {
	Derivation   *Derivation   `json:"derivation,omitempty" manifest:"optional"`
	Simulated    *Simulation   `json:"simulated,omitempty" manifest:"optional"`
	Schema       string        `json:"schema"`
	Study        string        `json:"study"`
	Synthetic    bool          `json:"synthetic"`
	Confirmation *Confirmation `json:"confirmation" manifest:"optional"`
	Target       Target        `json:"target"`
	Spec         *Spec         `json:"spec"`
	Files        []Source      `json:"files"`
	EnvProbes    []Probe       `json:"env_probes"`
	Steps        []Step        `json:"steps"`
	Extract      *Extract      `json:"extract"`
	Tolerance    *Tolerance    `json:"tolerance"`
	Reference    Reference     `json:"reference"`
}

// Simulation marks a run on generated data. Plan is the reference to the plan
// of the simulation, which this package only carries.
type Simulation struct {
	Plan     Plan   `json:"plan"`
	Scenario string `json:"scenario"`
	Rep      int    `json:"rep"`
}
type Plan struct {
	Study   PlanStudy `json:"study"`
	Kind    string    `json:"kind"`
	ID      string    `json:"id"`
	Version int       `json:"version"`
	SHA256  string    `json:"sha256"`
}
type PlanStudy struct {
	ID        string `json:"id"`
	Synthetic bool   `json:"synthetic"`
}

type CodeChange struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}
type Derivation struct {
	CodeChange    *CodeChange    `json:"code_change,omitempty" manifest:"optional"`
	Proposal      string         `json:"proposal"`
	ContentSHA256 string         `json:"content_sha256"`
	BaseRun       string         `json:"base_run"`
	BaseRunSHA256 string         `json:"base_run_sha256"`
	Changes       []LeverChange  `json:"changes"`
	Preview       PreviewBinding `json:"preview"`
	Mode          string         `json:"mode"`
	RequestID     string         `json:"request_id"`
	Authorization string         `json:"authorization"`
	Item          int            `json:"item"`
	SweepKey      string         `json:"sweep_key"`
	Replace       []Replacement  `json:"replace,omitempty" manifest:"optional"`
}

// Replacement names a registered file whose content differs from the base run.
type Replacement struct {
	Path      string `json:"path"`
	Role      string `json:"role"`
	OldSHA256 string `json:"old_sha256"`
	SHA256    string `json:"sha256"`
}
type PreviewBinding struct {
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
}
type LeverChange struct {
	Lever  string   `json:"lever"`
	Old    string   `json:"old,omitempty" manifest:"optional"`
	New    string   `json:"new,omitempty" manifest:"optional"`
	Base   []string `json:"base,omitempty" manifest:"optional"`
	Add    []string `json:"add,omitempty" manifest:"optional"`
	Remove []string `json:"remove,omitempty" manifest:"optional"`
}

type Confirmation struct {
	By     string `json:"by"`
	Digest string `json:"digest"`
}

type Target struct {
	Label string `json:"label"`
	Term  string `json:"term"`
}

type Spec struct {
	Sample     string `json:"sample"`
	Model      string `json:"model"`
	Parameters string `json:"parameters"`
}

type Source struct {
	Path   string `json:"path"`
	Role   string `json:"role"`
	SHA256 string `json:"sha256"`
	Rows   *Rows  `json:"rows,omitempty" manifest:"optional"`
}

type Rows struct {
	Format string `json:"format"`
}

type Probe struct {
	Name           string   `json:"name"`
	Argv           []string `json:"argv"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

type Step struct {
	Name           string     `json:"name"`
	Role           string     `json:"role"`
	Workdir        string     `json:"workdir"`
	Pipeline       [][]string `json:"pipeline"`
	Stdout         *string    `json:"stdout" manifest:"optional"`
	Outputs        []string   `json:"outputs"`
	TimeoutSeconds int        `json:"timeout_seconds"`
}

type Extract struct {
	Block    Block    `json:"block"`
	Estimate Estimate `json:"estimate"`
	N        Field    `json:"n"`
	Fit      []Fit    `json:"fit" manifest:"optional"`
	Sample   *Sample  `json:"sample" manifest:"optional"`
}

type Block struct {
	File            string   `json:"file"`
	Start           string   `json:"start"`
	StartOccurrence int      `json:"start_occurrence"`
	End             string   `json:"end"`
	Require         []string `json:"require"`
}

type Estimate struct {
	Occurrence    int `json:"occurrence"`
	TermField     int `json:"term_field"`
	EstimateField int `json:"estimate_field"`
	SEField       int `json:"se_field"`
}

type Field struct {
	Line       string `json:"line"`
	Occurrence int    `json:"occurrence"`
	Field      int    `json:"field"`
}

type Fit struct {
	Name         string `json:"name"`
	Line         string `json:"line"`
	Occurrence   int    `json:"occurrence"`
	Field        int    `json:"field"`
	ToleranceAbs string `json:"tolerance_abs"`
}

type Sample struct {
	File    string   `json:"file"`
	KeyCols []string `json:"key_cols"`
}

type Tolerance struct {
	EstimateAbs string `json:"estimate_abs"`
	SEAbs       string `json:"se_abs"`
	BlockAbs    string `json:"block_abs"`
}

type Reference struct {
	Kind       string             `json:"kind"`
	Files      map[string]string  `json:"files" manifest:"output"`
	SampleFile *string            `json:"sample_file" manifest:"optional"`
	Spec       *Spec              `json:"spec" manifest:"optional"`
	Commands   map[string]Command `json:"commands" manifest:"output"`
	FileSHA256 map[string]string  `json:"file_sha256" manifest:"output"`
	Env        map[string]string  `json:"env" manifest:"output"`
	Values     *Values            `json:"values" manifest:"transcribed"`
	Image      *string            `json:"image" manifest:"optional"`
}

type Command struct {
	Workdir  string     `json:"workdir"`
	Pipeline [][]string `json:"pipeline"`
}

type Values struct {
	Estimate string  `json:"estimate"`
	SE       *string `json:"se,omitempty" manifest:"optional"`
	N        *string `json:"n,omitempty" manifest:"optional"`
}

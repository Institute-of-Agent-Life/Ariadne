package assist

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

// Usage is what an assistant reported about its own consumption. Source is the
// provider's or session's id. An empty Model means that none was reported.
type Usage struct {
	Source, Model string
	Input, Output int64
	Dollars       json.Number
	Amount        *int64
}

type adapter struct {
	args  func(model string) []string
	parse func([]byte) Usage
	login []string // offline check of the sign-in state, if the tool has one
}

// Instructions arrive on standard input, never in the argument list. The outer
// sandbox replaces each tool's own, because sandboxes do not nest.
var adapters = map[string]adapter{
	"codex": {
		args: func(model string) []string {
			return []string{"exec", "--json", "--color", "never", "--ephemeral", "--skip-git-repo-check", "--ignore-user-config", "--ignore-rules", "--dangerously-bypass-approvals-and-sandbox", "--model", model, "-"}
		},
		parse: codexUsage,
		login: []string{"login", "status"},
	},
	"claude": {
		args: func(model string) []string {
			return []string{"--print", "--input-format", "text", "--output-format", "json", "--no-session-persistence", "--no-chrome", "--disable-slash-commands", "--dangerously-skip-permissions", "--model", model}
		},
		parse: claudeUsage,
		login: []string{"auth", "status"},
	},
	"agy": {
		// Without --no-server a shared server outside the sandbox does the work.
		args: func(model string) []string {
			return []string{"--no-server", "--disable-slash-commands", "--dangerously-skip-permissions", "--input-format", "text", "--output-format", "json", "--model", model, "--print"}
		},
		parse: func([]byte) Usage { return Usage{} }, // the help text names no usage fields
	},
	"fake": {
		args:  func(model string) []string { return []string{"--model", model} },
		parse: fakeUsage,
		login: []string{"--login-status"},
	},
}

func codexUsage(out []byte) Usage {
	var u Usage
	for line := range bytes.Lines(out) {
		var event struct {
			Type   string `json:"type"`
			Thread string `json:"thread_id"`
			Usage  *struct {
				Input  int64 `json:"input_tokens"`
				Output int64 `json:"output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(line, &event) != nil {
			continue
		}
		if event.Type == "thread.started" {
			u.Source = event.Thread
		}
		if event.Type == "turn.completed" && event.Usage != nil {
			u.Input += event.Usage.Input
			u.Output += event.Usage.Output
		}
	}
	if u.Input == 0 && u.Output == 0 {
		return Usage{}
	}
	return u
}

func claudeUsage(out []byte) Usage {
	var v struct {
		Session string      `json:"session_id"`
		Dollars json.Number `json:"total_cost_usd"`
		Usage   *struct {
			Input  int64 `json:"input_tokens"`
			Output int64 `json:"output_tokens"`
		} `json:"usage"`
		Models map[string]json.RawMessage `json:"modelUsage"`
	}
	if json.Unmarshal(out, &v) != nil || v.Usage == nil {
		return Usage{}
	}
	u := Usage{Source: v.Session, Input: v.Usage.Input, Output: v.Usage.Output, Dollars: v.Dollars}
	if len(v.Models) == 1 {
		for name := range v.Models {
			u.Model = name
		}
	}
	return u
}

// fakeUsage reads the last line of a synthetic assistant.
func fakeUsage(out []byte) Usage {
	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	var v struct {
		ID     string `json:"usage_id"`
		Model  string `json:"model"`
		Amount *int64 `json:"amount"`
	}
	if json.Unmarshal(lines[len(lines)-1], &v) != nil {
		return Usage{}
	}
	return Usage{Source: v.ID, Model: v.Model, Amount: v.Amount}
}

func arguments(name, model string) ([]string, error) {
	a, ok := adapters[name]
	if !ok || model == "" || model == "unknown" || strings.HasPrefix(model, "-") || strings.ContainsFunc(model, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return nil, ErrSetting
	}
	return a.args(model), nil
}

// command uses the tool that the bound identity was measured from, never a
// path from the settings.
func (x *work) command() ([]string, error) {
	who, err := policy.Remeasure(x.Store, x.job.Executor, nil)
	if err != nil {
		return nil, err
	}
	x.who = who
	parent, err := canonical(filepath.Join(x.Store.Root.Name(), folder(x.job.ID)))
	if err != nil {
		return nil, err
	}
	// An identity whose model is unknown does not say which model was allowed.
	if !within(parent, who.Workdir) || who.Model.Name != x.Channel.Model {
		return nil, ErrSetting
	}
	tool, err := filepath.EvalSymlinks(who.Tool.Path)
	if err != nil {
		return nil, ErrSetting
	}
	args, err := arguments(x.Channel.Adapter, x.Channel.Model)
	return append([]string{tool}, args...), err
}

// Evidence is one step of proof that a tool can be used. It says nothing about
// authorization or about a completed sample.
type Evidence struct {
	Step    string    `json:"step"` // found, handshake, authenticated
	Present bool      `json:"present"`
	At      time.Time `json:"at"`
	Command []string  `json:"command,omitempty"`
	Version string    `json:"version,omitempty"`
	SHA256  string    `json:"sha256,omitempty"`
	Reason  string    `json:"reason,omitempty"`
}

// Probe checks a tool without sending it any work. Output is kept only as a
// digest, apart from the version line. Nothing is written to disk.
func (c Channel) Probe(ctx context.Context, tool string) []Evidence {
	steps := []Evidence{{Step: "found"}, {Step: "handshake"}, {Step: "authenticated"}}
	for i := range steps {
		steps[i].At, steps[i].Reason = time.Now().UTC(), "前一步未通過"
	}
	a, known := adapters[c.Adapter]
	secret, err := c.secret()
	if !known || err != nil {
		steps[0].Reason = ErrSetting.Error()
		return steps
	}
	found := &steps[0]
	found.Command = []string{tool}
	raw, err := os.ReadFile(tool)
	st, e := os.Stat(tool)
	if !filepath.IsAbs(tool) || err != nil || e != nil || st.Mode().Perm()&0111 == 0 {
		found.Reason = "找不到可執行檔"
		return steps
	}
	found.Present, found.SHA256, found.Reason = true, digest(raw), ""

	hand := &steps[1]
	out, ok := c.ask(ctx, hand, secret, tool, "--version")
	if !ok {
		return steps
	}
	line, _, _ := strings.Cut(string(out), "\n")
	line = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, line)
	if secret != "" && strings.Contains(line, secret) {
		line = ""
	}
	hand.Version = string([]rune(line)[:min(200, len([]rune(line)))])
	steps[2].Version = hand.Version

	if len(a.login) == 0 {
		steps[2].Reason = "工具沒有離線的登入狀態命令"
		return steps
	}
	c.ask(ctx, &steps[2], secret, tool, a.login...)
	return steps
}

func (c Channel) ask(ctx context.Context, step *Evidence, secret, tool string, args ...string) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Env = environment()
	if secret != "" {
		cmd.Env = append(cmd.Env, c.Credential+"="+secret)
	}
	cmd.Dir = os.TempDir()
	out := buffer{limit: maxOutput}
	cmd.Stdout = &out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	step.At, step.Command = time.Now().UTC(), append([]string{tool}, args...)
	if err := cmd.Run(); err != nil {
		step.Reason = "命令未成功"
		return nil, false
	}
	step.Present, step.SHA256, step.Reason = true, digest(out.data), ""
	return out.data, true
}

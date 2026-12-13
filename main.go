package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/CaffeinatedPinguin/ai-cli/internal/platform"
)

type job struct {
	ID       string        `json:"id"`
	Dir      string        `json:"dir"`
	OpenCode string        `json:"opencode"`
	Agent    string        `json:"agent,omitempty"`
	Title    string        `json:"title,omitempty"`
	Model    string        `json:"model,omitempty"`
	Session  string        `json:"session,omitempty"`
	Prompt   string        `json:"prompt"`
	Key      string        `json:"key,omitempty"`
	Timeout  time.Duration `json:"round_timeout_ns,omitempty"`
}

type result struct {
	ID         string    `json:"id"`
	State      string    `json:"state"`
	ExitCode   int       `json:"exit_code"`
	Error      string    `json:"error,omitempty"`
	FinishedAt time.Time `json:"finished_at"`
	Session    string    `json:"session,omitempty"`
	Key        string    `json:"key,omitempty"`
	Worktree   string    `json:"worktree,omitempty"`
	Title      string    `json:"title,omitempty"`
	Agent      string    `json:"agent,omitempty"`
}

type jobState struct {
	Cancelable bool      `json:"cancelable,omitempty"`
	ID         string    `json:"id"`
	State      string    `json:"state"`
	PID        int       `json:"pid,omitempty"`
	PIDStart   string    `json:"pid_start,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	StartedAt  time.Time `json:"started_at,omitempty"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	Title      string    `json:"title,omitempty"`
	Agent      string    `json:"agent,omitempty"`
	Key        string    `json:"key,omitempty"`
	Worktree   string    `json:"worktree,omitempty"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: chaos start|status|wait|wait-any|kill|round [options]")
	}
	switch args[0] {
	case "round":
		return roundCommand(args[1:])
	case "start":
		return start(args[1:])
	case "status":
		return status(args[1:], false)
	case "wait":
		return status(args[1:], true)
	case "wait-any":
		return status(args[1:], true)
	case "kill":
		return killJob(args[1:])
	case "internal-approved":
		return approvedHead(args[1:])
	case "internal-review":
		return recordReview(args[1:])
	case "internal-run":
		if len(args) != 2 {
			return errors.New("internal-run requires a job directory")
		}
		return runJob(args[1])
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func start(args []string) error {
	f := flag.NewFlagSet("start", flag.ContinueOnError)
	root := f.String("state", "", "directory for job data")
	dir := f.String("dir", "", "OpenCode working directory")
	promptFile := f.String("prompt-file", "", "UTF-8 prompt file")
	oc := f.String("opencode", "opencode", "path to OpenCode executable")
	model := f.String("model", "", "provider/model#variant")
	session := f.String("session", "", "OpenCode session ID for continuation")
	agent := f.String("agent", "", "OpenCode agent")
	title := f.String("title", "", "human-readable run title")
	roundTimeout := f.Duration("round-timeout", 0, "maximum OpenCode execution time; zero disables the limit")
	key := f.String("key", "", "idempotency key; repeated starts reuse the same job")
	format := f.String("format", "json", "output format: json or id")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *format != "json" && *format != "id" {
		return errors.New("--format must be json or id")
	}
	if *roundTimeout < 0 {
		return errors.New("--round-timeout must not be negative")
	}
	if *root == "" || *dir == "" || *promptFile == "" {
		return errors.New("start requires --state, --dir and --prompt-file")
	}
	workdir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	info, err := os.Stat(workdir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("--dir must be a directory")
	}
	prompt, err := os.ReadFile(*promptFile)
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(prompt))) == 0 {
		return errors.New("prompt must not be empty")
	}
	rootPath, err := filepath.Abs(*root)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(rootPath, 0700); err != nil {
		return err
	}
	if *key != "" {
		if strings.TrimSpace(*key) == "" || len(*key) > 256 {
			return errors.New("--key must contain 1 to 256 non-space bytes")
		}
		if err := os.MkdirAll(filepath.Join(rootPath, "keys"), 0700); err != nil {
			return err
		}
		keyHash := sha256.Sum256([]byte(*key))
		keyPath := filepath.Join(rootPath, "keys", hex.EncodeToString(keyHash[:])+".json")
		reservation, err := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			var entry struct {
				ID string `json:"id"`
			}
			for attempt := 0; attempt < 50; attempt++ {
				b, e := os.ReadFile(keyPath)
				if e != nil {
					return e
				}
				if json.Unmarshal(b, &entry) == nil && validID(entry.ID) {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if !validID(entry.ID) {
				return errors.New("idempotency key reservation is unresolved")
			}
			existingDir := filepath.Join(rootPath, entry.ID)
			b, e := os.ReadFile(filepath.Join(existingDir, "job.json"))
			if e != nil {
				return errors.New("idempotency key points to an incomplete job reservation")
			}
			var existing job
			if json.Unmarshal(b, &existing) != nil {
				return errors.New("idempotency key points to an invalid job reservation")
			}
			requested := job{Dir: workdir, OpenCode: *oc, Agent: *agent, Title: *title, Model: *model, Session: *session, Prompt: string(prompt), Key: *key, Timeout: *roundTimeout}
			if !sameRequest(existing, requested) {
				return errors.New("idempotency key was already used for a different request")
			}
			st, e := readJobState(existingDir)
			if errors.Is(e, os.ErrNotExist) {
				st = jobState{ID: entry.ID, State: "unknown"}
			} else if e != nil {
				return e
			}
			if st.State == "pending" && time.Since(st.CreatedAt) > 30*time.Second {
				st.State = "unknown"
			}
			if out, done, e := readOutcome(rootPath, entry.ID); e != nil {
				return e
			} else if done {
				st.State = out.State
			}
			return writeStart(*format, map[string]any{"id": entry.ID, "state": st.State, "job_dir": existingDir, "worktree": existing.Dir, "key": existing.Key, "reused": true})
		}
		if err != nil {
			return err
		}
		defer func() {
			if reservation != nil {
				_ = reservation.Close()
				_ = os.Remove(keyPath)
			}
		}()
		id, jobDir, err := createJobDirectory(rootPath)
		if err != nil {
			return err
		}
		config := job{ID: id, Dir: workdir, OpenCode: *oc, Agent: *agent, Title: *title, Model: *model, Session: *session, Prompt: string(prompt), Key: *key, Timeout: *roundTimeout}
		data, err := json.Marshal(config)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(jobDir, "job.json"), data, 0600); err != nil {
			return err
		}
		initial := jobState{Cancelable: true, ID: id, State: "pending", CreatedAt: time.Now().UTC(), Title: *title, Agent: *agent, Key: *key, Worktree: workdir}
		if err = writeJSONAtomic(filepath.Join(jobDir, "state.json"), initial); err != nil {
			return err
		}
		entry, _ := json.Marshal(map[string]string{"id": id})
		if _, err = reservation.Write(entry); err != nil {
			return err
		}
		if err = reservation.Sync(); err != nil {
			return err
		}
		if err = reservation.Close(); err != nil {
			return err
		}
		reservation = nil
		return launchJob(id, jobDir, rootPath, *format)
	}
	id, jobDir, err := createJobDirectory(rootPath)
	if err != nil {
		return err
	}
	config := job{ID: id, Dir: workdir, OpenCode: *oc, Agent: *agent, Title: *title, Model: *model, Session: *session, Prompt: string(prompt), Timeout: *roundTimeout}
	data, err := json.Marshal(config)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(jobDir, "job.json"), data, 0600); err != nil {
		return err
	}
	initial := jobState{Cancelable: true, ID: id, State: "pending", CreatedAt: time.Now().UTC(), Title: *title, Agent: *agent, Worktree: workdir}
	if err := writeJSONAtomic(filepath.Join(jobDir, "state.json"), initial); err != nil {
		return err
	}
	return launchJob(id, jobDir, rootPath, *format)
}

func launchJob(id, jobDir, rootPath, format string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(jobDir, "runner.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(self, "internal-run", jobDir)
	cmd.Stdout, cmd.Stderr = log, log
	platform.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return markStartFailed(jobDir, id, err)
	}
	if err := cmd.Process.Release(); err != nil {
		return err
	}
	var j job
	if b, e := os.ReadFile(filepath.Join(jobDir, "job.json")); e == nil {
		_ = json.Unmarshal(b, &j)
	}
	return writeStart(format, map[string]any{"id": id, "state": "started", "job_dir": jobDir, "worktree": j.Dir, "key": j.Key})
}

func runJob(dir string) error {
	data, err := os.ReadFile(filepath.Join(dir, "job.json"))
	if err != nil {
		return err
	}
	var j job
	if err := json.Unmarshal(data, &j); err != nil {
		return err
	}
	res := result{ID: j.ID, State: "failed", ExitCode: -1}
	started := time.Now().UTC()
	state := jobState{Cancelable: true, ID: j.ID, State: "running", PID: os.Getpid(), PIDStart: platform.ProcessIdentity(os.Getpid()), CreatedAt: started, StartedAt: started, Title: j.Title, Agent: j.Agent, Key: j.Key, Worktree: j.Dir}
	if old, e := readJobState(dir); e == nil {
		state.CreatedAt = old.CreatedAt
	}
	if e := writeJSONAtomic(filepath.Join(dir, "state.json"), state); e != nil {
		return e
	}
	defer func() {
		res.FinishedAt = time.Now().UTC()
		res.Key, res.Worktree, res.Title, res.Agent = j.Key, j.Dir, j.Title, j.Agent
		res.Session = readSessionID(filepath.Join(dir, "opencode.jsonl"))
		e := writeJSONAtomic(filepath.Join(dir, "result.json"), res)
		if e != nil {
			fmt.Fprintln(os.Stderr, "writing result:", e)
		}
		state.State, state.FinishedAt = res.State, res.FinishedAt
		if e = writeJSONAtomic(filepath.Join(dir, "state.json"), state); e != nil {
			fmt.Fprintln(os.Stderr, "writing state:", e)
		}
	}()
	output, err := os.OpenFile(filepath.Join(dir, "opencode.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		res.Error = err.Error()
		return err
	}
	defer output.Close()
	stderr, err := os.OpenFile(filepath.Join(dir, "opencode.stderr"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		res.Error = err.Error()
		return err
	}
	defer stderr.Close()
	arguments := []string{"run", "--standalone", "--format", "json"}
	if j.Model != "" {
		arguments = append(arguments, "--model", j.Model)
	}
	if j.Agent != "" {
		arguments = append(arguments, "--agent", j.Agent)
	}
	if j.Title != "" {
		arguments = append(arguments, "--title", j.Title)
	}
	if j.Session != "" {
		arguments = append(arguments, "--session", j.Session)
	}
	arguments = append(arguments, j.Prompt)
	cmd := exec.Command(j.OpenCode, arguments...)
	platform.SuppressConsoleWindow(cmd)
	cmd.Dir, cmd.Stdout, cmd.Stderr = j.Dir, output, stderr
	err = runWorker(cmd, j.Timeout, filepath.Join(dir, "cancel"), &res)
	if err == nil {
		res.State = "completed"
		res.ExitCode = 0
		return nil
	}
	res.Error = err.Error()
	var exitErr *exec.ExitError
	if res.ExitCode == -1 && res.State == "failed" && errors.As(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
	}
	return err
}

func runWorker(cmd *exec.Cmd, timeout time.Duration, cancelPath string, res *result) error {
	if _, err := os.Stat(cancelPath); err == nil {
		res.State, res.ExitCode = "cancelled", 130
		return errors.New("round cancelled before worker start")
	} else if !errors.Is(err, os.ErrNotExist) {
		res.State = "unknown"
		return fmt.Errorf("checking cancellation: %w", err)
	}
	platform.PrepareWorkerTimeout(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	pid := cmd.Process.Pid
	identity := platform.ProcessIdentity(pid)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var deadline <-chan time.Time
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		deadline = timer.C
	}
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	reason, exitCode, state := fmt.Sprintf("round timed out after %s", timeout), 124, "failed"
waiting:
	for {
		select {
		case err := <-done:
			return err
		case <-deadline:
			break waiting
		case <-ticker.C:
			if _, err := os.Stat(cancelPath); err == nil {
				reason, exitCode, state = "round cancelled by client", 130, "cancelled"
				break waiting
			} else if !errors.Is(err, os.ErrNotExist) {
				fmt.Fprintln(os.Stderr, "checking cancellation:", err)
			}
		}
	}
	select {
	case err := <-done:
		return err
	default:
	}
	if err := platform.StopWorker(pid, identity); err != nil {
		res.State = "unknown"
		return fmt.Errorf("%s; worker shutdown could not be confirmed: %w", reason, err)
	}
	select {
	case <-done:
		res.State, res.ExitCode = state, exitCode
		return errors.New(reason)
	case <-time.After(5 * time.Second):
		res.State = "unknown"
		return fmt.Errorf("%s; worker did not exit after stop", reason)
	}
}

func writeStart(format string, response map[string]any) error {
	if format == "id" {
		id, ok := response["id"].(string)
		if !ok || !validID(id) {
			return errors.New("start response has invalid ID")
		}
		_, err := fmt.Fprintln(os.Stdout, id)
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(response)
}

func writeFields(out result) error {
	if !validID(out.ID) {
		return errors.New("result has invalid ID")
	}
	switch out.State {
	case "pending", "running", "completed", "failed", "cancelled", "lost", "unknown":
	default:
		return errors.New("result has invalid state")
	}
	_, err := fmt.Fprintf(os.Stdout, "%s\t%s\t%d\n", out.ID, out.State, out.ExitCode)
	return err
}
func status(args []string, wait bool) error {
	f := flag.NewFlagSet("status", flag.ContinueOnError)
	root := f.String("state", "", "directory for job data")
	id := f.String("id", "", "comma-separated job IDs")
	timeout := f.Duration("timeout", 30*time.Minute, "maximum wait")
	format := f.String("format", "json", "output format: json or fields")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *format != "json" && *format != "fields" {
		return errors.New("--format must be json or fields")
	}
	if *root == "" {
		return errors.New("requires --state")
	}
	if *id == "" {
		if *format != "json" {
			return errors.New("--format fields requires --id")
		}
		if wait {
			return errors.New("wait requires --id")
		}
		return listJobs(*root)
	}
	ids := strings.Split(*id, ",")
	for i := range ids {
		ids[i] = strings.TrimSpace(ids[i])
		if ids[i] == "" {
			return errors.New("invalid job ID")
		}
	}
	rootPath, err := filepath.Abs(*root)
	if err != nil {
		return err
	}
	for _, v := range ids {
		if !validID(v) {
			return errors.New("invalid job ID")
		}
		if _, err := os.Stat(filepath.Join(rootPath, v, "job.json")); err != nil {
			return err
		}
	}
	if !wait && len(ids) != 1 {
		return errors.New("status requires exactly one job ID")
	}
	if *timeout < 0 {
		return errors.New("timeout must not be negative")
	}
	deadline := time.Now().Add(*timeout)
	for {
		outcomes := make([]result, 0, len(ids))
		for _, v := range ids {
			outcome, done, err := readOutcome(rootPath, v)
			if err != nil {
				return err
			}
			if done {
				outcomes = append(outcomes, outcome)
			}
		}
		if len(outcomes) > 0 {
			sort.Slice(outcomes, func(i, j int) bool {
				if outcomes[i].FinishedAt.Equal(outcomes[j].FinishedAt) {
					return outcomes[i].ID < outcomes[j].ID
				}
				return outcomes[i].FinishedAt.Before(outcomes[j].FinishedAt)
			})
			if *format == "fields" {
				return writeFields(outcomes[0])
			}
			return json.NewEncoder(os.Stdout).Encode(outcomes[0])
		}
		if !wait {
			st, err := readJobState(filepath.Join(rootPath, ids[0]))
			if errors.Is(err, os.ErrNotExist) {
				st = jobState{ID: ids[0], State: "unknown"}
			} else if err != nil {
				return err
			}
			if st.State == "running" && (st.PID <= 0 || st.PIDStart == "" || platform.ProcessStatus(st.PID, st.PIDStart) == "unknown") {
				st.State = "unknown"
			}
			if st.State == "pending" && !st.CreatedAt.IsZero() && time.Since(st.CreatedAt) > 30*time.Second {
				st.State = "unknown"
			}
			if *format == "fields" {
				return writeFields(result{ID: st.ID, State: st.State, ExitCode: 0})
			}
			return json.NewEncoder(os.Stdout).Encode(st)
		}
		if time.Now().After(deadline) {
			return errors.New("wait timed out; worker may still be running")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

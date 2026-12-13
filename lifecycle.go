package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/CaffeinatedPinguin/ai-cli/internal/platform"
)

type jobSummary struct {
	ID         string    `json:"id"`
	State      string    `json:"state"`
	Title      string    `json:"title,omitempty"`
	Agent      string    `json:"agent,omitempty"`
	Key        string    `json:"key,omitempty"`
	Worktree   string    `json:"worktree,omitempty"`
	Session    string    `json:"session,omitempty"`
	CreatedAt  time.Time `json:"created_at,omitempty"`
	StartedAt  time.Time `json:"started_at,omitempty"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	ExitCode   *int      `json:"exit_code,omitempty"`
	Error      string    `json:"error,omitempty"`
}

func listJobs(root string) error {
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return json.NewEncoder(os.Stdout).Encode([]jobSummary{})
	}
	if err != nil {
		return err
	}
	jobs := make([]jobSummary, 0)
	for _, entry := range entries {
		if !entry.IsDir() || !validID(entry.Name()) {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		b, e := os.ReadFile(filepath.Join(dir, "job.json"))
		if e != nil {
			if !errors.Is(e, os.ErrNotExist) {
				return fmt.Errorf("job %s: reading job.json: %w", entry.Name(), e)
			}
			jobs = append(jobs, jobSummary{ID: entry.Name(), State: "unknown", Error: "job.json is missing"})
			continue
		}
		var config job
		if e = json.Unmarshal(b, &config); e != nil {
			jobs = append(jobs, jobSummary{ID: entry.Name(), State: "unknown", Error: "job.json is invalid: " + e.Error()})
			continue
		}
		if config.ID != entry.Name() {
			jobs = append(jobs, jobSummary{ID: entry.Name(), State: "unknown", Error: "job.json ID does not match directory"})
			continue
		}
		state, e := readJobState(dir)
		if errors.Is(e, os.ErrNotExist) {
			state = jobState{ID: config.ID, State: "unknown"}
		} else if e != nil {
			return fmt.Errorf("job %s: reading state: %w", config.ID, e)
		}
		item := jobSummary{ID: config.ID, State: state.State, Title: config.Title, Agent: config.Agent, Key: config.Key, Worktree: config.Dir, CreatedAt: state.CreatedAt, StartedAt: state.StartedAt, FinishedAt: state.FinishedAt}
		if state.State == "pending" && !state.CreatedAt.IsZero() && time.Since(state.CreatedAt) > 30*time.Second {
			item.State = "unknown"
		}
		if state.State == "running" && (state.PID <= 0 || state.PIDStart == "" || platform.ProcessStatus(state.PID, state.PIDStart) == "unknown") {
			item.State = "unknown"
		}
		if out, done, e := readOutcome(root, config.ID); e != nil {
			return e
		} else if done {
			item.State, item.Session, item.FinishedAt, item.Error = out.State, out.Session, out.FinishedAt, out.Error
			code := out.ExitCode
			item.ExitCode = &code
		}
		jobs = append(jobs, item)
	}
	sort.Slice(jobs, func(i, j int) bool {
		if jobs[i].CreatedAt.Equal(jobs[j].CreatedAt) {
			return jobs[i].ID < jobs[j].ID
		}
		return jobs[i].CreatedAt.Before(jobs[j].CreatedAt)
	})
	return json.NewEncoder(os.Stdout).Encode(jobs)
}

func createJobDirectory(root string) (string, string, error) {
	for attempt := 0; attempt < 16; attempt++ {
		var bytes [12]byte
		if _, err := rand.Read(bytes[:]); err != nil {
			return "", "", err
		}
		id := hex.EncodeToString(bytes[:])
		dir := filepath.Join(root, id)
		if err := os.Mkdir(dir, 0700); err == nil {
			return id, dir, nil
		} else if !errors.Is(err, os.ErrExist) {
			return "", "", err
		}
	}
	return "", "", errors.New("could not reserve a unique job ID after 16 attempts")
}

func sameRequest(existing, requested job) bool {
	return existing.Dir == requested.Dir && existing.OpenCode == requested.OpenCode && existing.Agent == requested.Agent &&
		existing.Title == requested.Title && existing.Model == requested.Model && existing.Session == requested.Session &&
		existing.Prompt == requested.Prompt && existing.Key == requested.Key && existing.Timeout == requested.Timeout
}

func validID(id string) bool {
	if len(id) != 24 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func retryStateIO(operation func() error) error {
	for i := 0; ; i++ {
		err := operation()
		if !platform.StateFileBusy(err) || i == 19 {
			return err
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func readStateFile(path string) ([]byte, error) {
	var data []byte
	err := retryStateIO(func() error {
		var err error
		data, err = os.ReadFile(path)
		return err
	})
	return data, err
}

func readJobState(dir string) (jobState, error) {
	b, err := readStateFile(filepath.Join(dir, "state.json"))
	if err != nil {
		return jobState{}, err
	}
	var state jobState
	if err := json.Unmarshal(b, &state); err != nil {
		return jobState{}, err
	}
	if state.ID == "" {
		return jobState{}, errors.New("invalid state: missing id")
	}
	return state, nil
}

func writeJSONAtomic(path string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return atomicWrite(path, b)
}

func atomicWrite(path string, b []byte) error {
	return atomicCopy(path, bytes.NewReader(b))
}
func atomicCopy(path string, src io.Reader) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".state-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := io.Copy(tmp, src); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return retryStateIO(func() error { return os.Rename(tmpName, path) })
}

func markStartFailed(dir, id string, cause error) error {
	now := time.Now().UTC()
	out := result{ID: id, State: "failed", ExitCode: -1, Error: cause.Error(), FinishedAt: now}
	if err := writeJSONAtomic(filepath.Join(dir, "result.json"), out); err != nil {
		return fmt.Errorf("starting worker: %v; writing failure state: %w", cause, err)
	}
	state := jobState{ID: id, State: "failed", CreatedAt: now, FinishedAt: now}
	if old, err := readJobState(dir); err == nil {
		state = old
		state.State = "failed"
		state.FinishedAt = now
	}
	if err := writeJSONAtomic(filepath.Join(dir, "state.json"), state); err != nil {
		return fmt.Errorf("starting worker: %v; writing failure state: %w", cause, err)
	}
	return cause
}

// A missing exit_code must not decode to a successful zero exit.
func decodeResult(data []byte, id string) (result, error) {
	var record struct {
		result
		Code *int `json:"exit_code"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return result{}, err
	}
	if record.ID != id || record.Code == nil {
		return result{}, errors.New("invalid result record: missing exit code or mismatched ID")
	}
	record.ExitCode = *record.Code
	switch {
	case record.State == "completed" && record.ExitCode == 0:
	case record.State == "failed" && record.ExitCode != 0:
	case record.State == "unknown" && record.ExitCode == -1:
	case record.State == "cancelled" && record.ExitCode == 130:
	default:
		return result{}, errors.New("invalid result record: inconsistent terminal state and exit code")
	}
	return record.result, nil
}

// Request cancellation through the existing runner so it can stop just its own worker and write a result.
func killJob(args []string) error {
	f := flag.NewFlagSet("kill", flag.ContinueOnError)
	root := f.String("state", "", "directory for job data")
	id := f.String("id", "", "one Chaos job ID")
	timeout := f.Duration("timeout", 30*time.Second, "maximum wait for cancellation confirmation")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *root == "" || !validID(*id) || *timeout < 0 || f.NArg() != 0 {
		return errors.New("kill requires --state and one valid --id; timeout cannot be negative")
	}
	dir := filepath.Join(*root, *id)
	deadline := time.Now().Add(*timeout)
	requested := false
	for {
		out, done, err := readOutcome(*root, *id)
		if err != nil {
			return err
		}
		if done {
			if out.State != "cancelled" {
				return fmt.Errorf("job %s ended as %s; no confirmed cancellation", *id, out.State)
			}
			return json.NewEncoder(os.Stdout).Encode(out)
		}
		if !requested {
			st, err := readJobState(dir)
			if err != nil {
				return err
			}
			if st.ID != *id || !st.Cancelable ||
				(st.State != "pending" && (st.State != "running" || st.PID <= 0 ||
					st.PIDStart == "" || platform.ProcessStatus(st.PID, st.PIDStart) != "alive")) {
				return errors.New("runner unavailable or incompatible; cannot safely cancel this job")
			}
			if err := os.Mkdir(filepath.Join(dir, "cancel"), 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			requested = true
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("cancellation requested for %s but not yet confirmed; retry kill or check status", *id)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func readOutcome(root, id string) (result, bool, error) {
	dir := filepath.Join(root, id)
	b, err := readStateFile(filepath.Join(dir, "result.json"))
	if err == nil {
		out, err := decodeResult(b, id)
		if err != nil {
			return result{}, false, err
		}
		if out.FinishedAt.IsZero() {
			if info, e := os.Stat(filepath.Join(dir, "result.json")); e == nil {
				out.FinishedAt = info.ModTime().UTC()
			}
		}
		if configBytes, e := os.ReadFile(filepath.Join(dir, "job.json")); e == nil {
			var config job
			if json.Unmarshal(configBytes, &config) == nil {
				out.Key = config.Key
				out.Worktree = config.Dir
				out.Title = config.Title
				out.Agent = config.Agent
			}
		}
		return out, true, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return result{}, false, err
	}
	state, err := readJobState(dir)
	if errors.Is(err, os.ErrNotExist) {
		return result{}, false, nil
	}
	if err != nil {
		return result{}, false, err
	}
	if state.ID != id {
		return result{}, false, errors.New("job state ID mismatch")
	}
	if state.State == "running" && state.PID > 0 && state.PIDStart != "" && platform.ProcessStatus(state.PID, state.PIDStart) == "dead" {
		// Recheck after observing process exit: the runner may have published its
		// result between our first read and the process liveness check.
		if b, e := readStateFile(filepath.Join(dir, "result.json")); e == nil {
			out, e := decodeResult(b, id)
			return out, e == nil, e
		} else if !errors.Is(e, os.ErrNotExist) {
			return result{}, false, e
		}
		now := time.Now().UTC()
		out := result{ID: id, State: "lost", ExitCode: -1, Error: "worker exited before writing a result", FinishedAt: now}
		return out, true, nil
	}
	if state.State == "pending" && !state.CreatedAt.IsZero() && time.Since(state.CreatedAt) > 30*time.Second {
		return result{ID: id, State: "unknown", ExitCode: -1, Error: "job remained pending without a confirmed runner", FinishedAt: state.CreatedAt.Add(30 * time.Second)}, true, nil
	}
	return result{}, false, nil
}

func readSessionID(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 4096), 4*1024*1024)
	last := ""
	for s.Scan() {
		var event map[string]any
		if json.Unmarshal(s.Bytes(), &event) == nil {
			if id := topLevelSessionID(event); id != "" {
				last = id
			}
		}
	}
	if s.Err() != nil {
		fmt.Fprintln(os.Stderr, "reading session ID:", s.Err())
		return ""
	}
	return last
}

func topLevelSessionID(event map[string]any) string {
	for key, item := range event {
		if strings.EqualFold(key, "sessionID") || strings.EqualFold(key, "session_id") {
			if s, ok := item.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

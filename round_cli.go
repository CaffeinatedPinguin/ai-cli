package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"

	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CaffeinatedPinguin/ai-cli/internal/platform"
)

var roundName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]*$")

type roundConfig struct {
	project, data, tools, runs, state, specs, root, base string
	maxParallel, testTimeout                             int
	roundTimeout                                         time.Duration
}

type nativeRound struct {
	SpecVersion  int    `json:",omitempty"`
	SpecSHA      string `json:",omitempty"`
	Head         string `json:",omitempty"`
	ExplorerHead string `json:",omitempty"`
	Explorer     bool   `json:",omitempty"`
	Project      string
	Task         string
	Number       int
	Repo         string
	Worktree     string
	StateDir     string
	OpenCode     string
	Model        string
	Session      string
	Prompt       string
	Timeout      time.Duration
	ID           string
	Created      time.Time
}

type roundEvent struct {
	Kind           string `json:"kind,omitempty"`
	Question       string `json:"question,omitempty"`
	Answer         string `json:"answer,omitempty"`
	Project        string `json:"project"`
	Task           string `json:"task"`
	Round          int    `json:"round"`
	ID             string `json:"id,omitempty"`
	Worktree       string `json:"worktree,omitempty"`
	State          string `json:"state"`
	ExitCode       *int   `json:"exit_code,omitempty"`
	ReviewRecorded bool   `json:"review_recorded"`
}

func roundCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: chaos round launch|explore|status|doctor|wait-any|kill-round [options]")
	}
	command := args[0]
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	project := f.String("project", "", "orchestration project")
	data := f.String("data", os.Getenv("ORCH_DATA"), "orchestration data directory (ORCH_DATA)")
	tools := f.String("tools", os.Getenv("CHAOS_TOOLS"), "ai/orchestration directory (CHAOS_TOOLS)")
	state := f.String("state", os.Getenv("CHAOS_STATE"), "override job state directory (CHAOS_STATE)")
	var task, question, repo, model, oc string
	var number, specVersion int
	var timeout time.Duration
	switch command {
	case "launch", "explore":
		f.StringVar(&repo, "repo", "", "repository in the project ROOT")
		f.StringVar(&model, "model", "", "provider/model#variant")
		f.StringVar(&oc, "opencode", getenvDefault("OPENCODE_BIN", "opencode"), "OpenCode executable")
		if command == "explore" {
			f.StringVar(&question, "question", "", "question ID (specs/<project>/q/<id>.md)")
		} else {
			f.StringVar(&task, "task", "", "task ID")
			f.IntVar(&number, "round", 1, "round number")
			f.IntVar(&specVersion, "spec-version", 0, "use a specific version of the task spec")
		}
	case "kill-round":
		f.StringVar(&task, "task", "", "task ID")
		f.StringVar(&question, "question", "", "explorer question ID")
		f.IntVar(&number, "round", 1, "round number")
		f.DurationVar(&timeout, "timeout", 30*time.Second, "maximum wait for confirmation")
	case "wait-any":
		f.DurationVar(&timeout, "timeout", 40*time.Minute, "maximum wait before a heartbeat")
	case "status", "doctor":
	default:
		return fmt.Errorf("unknown round command %q", command)
	}
	if err := f.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if !roundName.MatchString(*project) || *data == "" || f.NArg() != 0 || timeout < 0 {
		return errors.New("round commands require --project and --data (or ORCH_DATA)")
	}
	if command == "explore" || question != "" {
		if !roundName.MatchString(question) || task != "" || (command == "kill-round" && number != 1) {
			return errors.New("requires one question ID without --task or --round")
		}
		task, number = question, 1
	} else if (command == "launch" || command == "kill-round") && (!roundName.MatchString(task) || number < 1 || specVersion < 0) {
		return errors.New("requires a task ID, positive round number and nonnegative spec version")
	}
	c, err := loadRoundConfig(*project, *data, *tools, *state, command == "launch" || command == "explore")
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	switch command {
	case "launch", "explore":
		if !roundName.MatchString(repo) {
			return errors.New("launch requires a repository name")
		}
		if model == "" {
			model = "opencode-go/deepseek-v4.1-flash"
		}
		if !strings.Contains(model, "#") {
			model += "#" + getenvDefault("VARIANT_OVERRIDE", "high")
		}
		if strings.ContainsAny(oc, "/\\") {
			oc = nativePath(oc)
		}
		r, err := c.launch(task, number, repo, oc, model, command == "explore", specVersion)
		if err != nil {
			return err
		}
		event, _, _, err := c.observe(r)
		if err != nil {
			return err
		}
		return out.Encode(event)
	case "kill-round":
		stem := roundStem(task, number)
		if question != "" {
			stem = "explore-" + question
		}
		r, err := c.readRound(stem)
		if err != nil {
			return err
		}
		if r.Project != c.project || r.ID == "" {
			return errors.New("no mapped Chaos job for this project and round")
		}
		return killJob([]string{"--state", r.StateDir, "--id", r.ID, "--timeout", timeout.String()})
	case "doctor":
		findings, err := c.diagnose()
		if err != nil {
			return err
		}
		return out.Encode(findings)
	case "status":
		events, err := c.roundStatus()
		if err != nil {
			return err
		}
		return out.Encode(events)
	default:
		event, err := c.waitAny(timeout)
		if err != nil {
			return err
		}
		return out.Encode(event)
	}
}

func getenvDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func roundStem(task string, number int) string {
	return fmt.Sprintf("%s.r%d", task, number)
}

func (r nativeRound) stem() string {
	if r.Explorer {
		return "explore-" + r.Task
	}
	return roundStem(r.Task, r.Number)
}

func (c roundConfig) readRound(stem string) (nativeRound, error) {
	var r nativeRound
	data, err := readStateFile(filepath.Join(c.runs, stem+".round.json"))
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return r, err
	}
	if r.stem() != stem || r.Project == "" || r.Worktree == "" || r.StateDir == "" || (r.ID != "" && !validID(r.ID)) {
		return r, fmt.Errorf("invalid native round record: %s", stem)
	}
	return r, nil
}

func (c roundConfig) writeState(r nativeRound, line string) error {
	return atomicWrite(filepath.Join(c.runs, r.stem()+".state"), []byte(line+"\n"))
}

func (c roundConfig) writeRound(r nativeRound) error {
	return writeJSONAtomic(filepath.Join(c.runs, r.stem()+".round.json"), r)
}

// Compatible with the Bash scripts' directory locks. An orphaned lock needs inspection.
func roundLock(dir string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return nil, err
	}
	for i := 0; i < 50; i++ {
		err := os.Mkdir(dir, 0700)
		if err == nil {
			owner := filepath.Join(dir, "owner")
			if err := os.WriteFile(owner, []byte(strconv.Itoa(os.Getpid())+"\n"), 0600); err != nil {
				_ = os.Remove(dir)
				return nil, err
			}
			return func() { _ = os.Remove(owner); _ = os.Remove(dir) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, fmt.Errorf("lock busy: %s; if its owner exited, inspect before moving it", dir)
}

func (c roundConfig) launch(task string, number int, repo, oc, model string, explorer bool, specVersion int) (nativeRound, error) {
	stem := (nativeRound{Task: task, Number: number, Explorer: explorer}).stem()
	agent, title, key := "worker", fmt.Sprintf("%s-r%d", task, number), fmt.Sprintf("%s/%s/r%d", c.project, task, number)
	if explorer {
		agent, title, key = "explorer", stem, c.project+"/explore/"+task
	}
	if len(key) > 256 {
		return nativeRound{}, errors.New("round idempotency key exceeds 256 bytes")
	}

	release, err := roundLock(filepath.Join(c.runs, ".locks", "launch-"+stem))
	if err != nil {
		return nativeRound{}, err
	}
	defer release()
	unlock, err := roundLock(filepath.Join(c.runs, ".locks", "admission"))
	if err != nil {
		return nativeRound{}, err
	}
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()

	r, err := c.readRound(stem)
	fresh := errors.Is(err, os.ErrNotExist)
	switch {
	case err == nil:
		if (specVersion != 0 && specVersion != r.SpecVersion) || r.Explorer != explorer || r.Project != c.project || r.Repo != repo || r.OpenCode != oc || r.Model != model || r.StateDir != c.state {
			return r, errors.New("round already reserved with different settings")
		}
		if r.ID != "" {
			return r, nil
		}
		unlock()
		unlock = nil
		if err := validateRoundWorktree(r); err != nil {
			return r, err
		}
	case !errors.Is(err, os.ErrNotExist):
		return r, err
	default:
		entries, err := os.ReadDir(c.runs)
		if err != nil {
			return r, err
		}
		running := 0
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), task+".r") && strings.HasSuffix(entry.Name(), ".round.json") {
				if _, err := os.Stat(filepath.Join(c.runs, strings.TrimSuffix(entry.Name(), ".round.json")+".state")); err != nil {
					return r, fmt.Errorf("previous round has incomplete bookkeeping: %s", entry.Name())
				}
			}
			name := entry.Name()
			if !strings.HasSuffix(name, ".state") {
				continue
			}
			parts, err := roundStateFields(filepath.Join(c.runs, name))
			// A concurrent preparation may have rolled back its reservation.
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return r, err
			}
			owned := parts[3] == c.project
			// The per-stem lock excludes a live launcher for this reservation.
			if owned && name == stem+".state" && parts[0] == "starting" {
				continue
			}
			sameTask := name == stem+".state" || (!explorer && strings.HasPrefix(name, task+".r"))
			if sameTask && (!owned || parts[0] != "done" || name == stem+".state") {
				return r, fmt.Errorf("round state already occupied: %s", name)
			}
			if owned && parts[0] != "done" {
				// A confirmed exit frees capacity, but the same task still needs finalization.
				if parts[0] == "running" && c.workerExited(strings.TrimSuffix(name, ".state")) {
					continue
				}
				running++
			}
		}
		if running >= c.maxParallel {
			return r, fmt.Errorf("WAVE FULL: %d of %d rounds", running, c.maxParallel)
		}
		r = nativeRound{Project: c.project, Task: task, Number: number, Repo: repo,
			Worktree: filepath.Join(c.root, "_wt", repo+"-"+task), StateDir: c.state,
			OpenCode: oc, Model: model, Timeout: c.roundTimeout, Created: time.Now()}
		r.Explorer = explorer
		r.SpecVersion = specVersion
		if err := c.writeState(r, fmt.Sprintf("starting %d %d %s", os.Getpid(), r.Created.Unix(), r.Project)); err != nil {
			return r, err
		}
		unlock()
		unlock = nil
		prepared := false
		defer func() {
			if !prepared {
				_ = os.Remove(filepath.Join(c.runs, stem+".state"))
			}
		}()
		if explorer {
			r.Worktree = filepath.Join(c.root, "_wt", ".explore", repo, c.project, task)
			r.Timeout = 30 * time.Minute
			r.Prompt = filepath.Join(r.Worktree, ".task", "prompt.txt")
			if err := c.prepareExplorer(&r); err != nil {
				return r, err
			}
		} else {
			r.Prompt = filepath.Join(r.Worktree, ".task", fmt.Sprintf("prompt.r%d.txt", number))
			if err := c.prepare(&r); err != nil {
				return r, err
			}
		}
		if err := c.writeRound(r); err != nil {
			return r, err
		}
		prepared = true
	}
	self, err := os.Executable()
	if err != nil {
		return r, err
	}
	args := []string{"start", "--state", r.StateDir, "--dir", r.Worktree, "--prompt-file", r.Prompt,
		"--opencode", r.OpenCode, "--agent", agent, "--title", title,
		"--model", r.Model, "--session", r.Session, "--round-timeout", r.Timeout.String(),
		"--key", key, "--format", "id"}
	cmd := exec.Command(self, args...)
	platform.SuppressConsoleWindow(cmd)
	id, err := cmd.Output()
	if err != nil {
		// start reserves its key before it can spawn a runner. Never release
		// capacity when an earlier attempt or a job may still own the worktree.
		if fresh {
			keyPath := filepath.Join(r.StateDir, "keys", fmt.Sprintf("%x.json", sha256.Sum256([]byte(key))))
			if _, e := os.Stat(keyPath); errors.Is(e, os.ErrNotExist) {
				if e := os.Remove(filepath.Join(c.runs, stem+".round.json")); e == nil {
					_ = os.Remove(filepath.Join(c.runs, stem+".state"))
				}
			}
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return r, fmt.Errorf("Chaos start: %w: %s", err, exit.Stderr)
		}
		return r, err
	}
	r.ID = strings.TrimSpace(string(id))
	if !validID(r.ID) {
		return r, errors.New("invalid job ID returned by Chaos")
	}
	if err := atomicWrite(filepath.Join(c.runs, stem+".chaos-id"), []byte(r.ID+"\n")); err != nil {
		return r, err
	}
	if err := c.writeState(r, fmt.Sprintf("running %d %d %s", os.Getpid(), r.Created.Unix(), r.Project)); err != nil {
		return r, err
	}
	return r, c.writeRound(r)
}

func (c roundConfig) workerExited(stem string) bool {
	r, err := c.readRound(stem)
	if err != nil || r.Project != c.project || r.ID == "" {
		return false
	}
	b, err := readStateFile(filepath.Join(r.StateDir, r.ID, "result.json"))
	if err != nil {
		return false
	}
	o, err := decodeResult(b, r.ID)
	return err == nil && (o.State == "completed" || o.State == "failed" || o.State == "cancelled")
}

func roundStateFields(file string) ([]string, error) {
	data, err := readStateFile(file)
	if err != nil {
		return nil, err
	}
	f := strings.Fields(string(data))
	if len(f) != 4 || (f[0] != "starting" && f[0] != "running" && f[0] != "done") {
		return nil, fmt.Errorf("invalid round state: %s", file)
	}
	return f, nil
}

func (c roundConfig) rounds() ([]nativeRound, error) {
	entries, err := os.ReadDir(c.runs)
	if err != nil {
		return nil, err
	}
	var list []nativeRound
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".round.json") {
			continue
		}
		r, err := c.readRound(strings.TrimSuffix(entry.Name(), ".round.json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		} // launch rolled back during the scan
		if err != nil {
			return nil, err
		}
		if r.Project == c.project {
			list = append(list, r)
		}
	}
	return list, nil
}

func (c roundConfig) observe(r nativeRound) (roundEvent, result, bool, error) {
	e := roundEvent{Project: r.Project, Task: r.Task, Round: r.Number, ID: r.ID, Worktree: r.Worktree, State: "recover"}
	if r.Explorer {
		e.Kind, e.Question = "explorer", r.Task
	}
	parts, err := roundStateFields(filepath.Join(c.runs, r.stem()+".state"))
	final := err == nil && parts[0] == "done" && parts[3] == c.project
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return e, result{}, false, err
	}
	if r.ID == "" {
		return e, result{}, false, nil
	}
	o, terminal, err := readOutcome(r.StateDir, r.ID)
	if err != nil {
		return e, o, false, err
	}
	if terminal {
		e.State, e.ExitCode = o.State, &o.ExitCode
		if !final && (o.State == "completed" || o.State == "failed" || o.State == "cancelled") {
			e.State = "finalize"
		}
		if r.Explorer && final {
			code, err := strconv.Atoi(parts[1])
			if err != nil {
				return e, o, false, err
			}
			e.ExitCode = &code
			if code == 0 && o.State == "completed" {
				e.Answer = filepath.Join(c.runs, r.Task+".answer.md")
			}
			if code != 0 && o.State == "completed" {
				e.State = "failed"
			}
		}
		return e, o, terminal, nil
	}
	st, err := readJobState(filepath.Join(r.StateDir, r.ID))
	if err != nil {
		return e, o, false, err
	}
	if st.ID != r.ID {
		return e, o, false, errors.New("mismatched job state")
	}
	e.State = st.State
	if st.State == "running" && (st.PID <= 0 || st.PIDStart == "" || platform.ProcessStatus(st.PID, st.PIDStart) == "unknown") {
		e.State = "unknown"
	}
	return e, o, false, nil
}

func (c roundConfig) reviewed() (map[string]string, error) {
	data, err := os.ReadFile(filepath.Join(c.runs, "log.jsonl"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ret := map[string]string{}
	for i, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row struct {
			Task         string
			Round        int
			ApprovedHead string `json:"approved_head"`
		}
		if json.Unmarshal([]byte(line), &row) != nil || row.Task == "" || row.Round < 1 {
			return nil, fmt.Errorf("invalid log.jsonl record on line %d", i+1)
		}
		ret[roundStem(row.Task, row.Round)] = row.ApprovedHead
	}
	return ret, nil
}

func (c roundConfig) roundStatus() ([]roundEvent, error) {
	list, err := c.rounds()
	if err != nil {
		return nil, err
	}
	review, err := c.reviewed()
	if err != nil {
		return nil, err
	}
	events := make([]roundEvent, 0, len(list))
	for _, r := range list {
		e, _, _, err := c.observe(r)
		if err != nil {
			return nil, err
		}
		_, e.ReviewRecorded = review[r.stem()]
		events = append(events, e)
	}
	return events, nil
}

func (c roundConfig) waitAny(timeout time.Duration) (roundEvent, error) {
	start := time.Now()
	deadline := start.Add(timeout)
	var list []nativeRound
	var review map[string]string
	var refresh time.Time
	for {
		refreshed := !time.Now().Before(refresh)
		if refreshed {
			var err error
			list, review, err = c.pendingRounds()
			if err != nil {
				return roundEvent{}, err
			}
			refresh = time.Now().Add(10 * time.Second)
		}
		type candidate struct {
			round   nativeRound
			event   roundEvent
			outcome result
		}
		var ready []candidate
		var attention *roundEvent
		active := false
		for _, r := range list {
			e, o, terminal, err := c.observe(r)
			if err != nil {
				return e, err
			}
			switch e.State {
			case "pending", "running":
				active = true
			case "recover", "lost", "unknown":
				v := e
				attention = &v
			default:
				_, recorded := review[r.stem()]
				if terminal && (e.State == "finalize" || (!r.Explorer && !recorded)) {
					ready = append(ready, candidate{r, e, o})
				}
			}
		}
		if len(ready) > 0 {
			if !refreshed {
				refresh = time.Time{}
				continue
			}
			sort.SliceStable(ready, func(i, j int) bool {
				// Finalizing frees a slot and unblocks reviews, so it goes before a round that only waits for review.
				fi, fj := ready[i].event.State == "finalize", ready[j].event.State == "finalize"
				if fi != fj {
					return fi
				}
				return ready[i].outcome.FinishedAt.Before(ready[j].outcome.FinishedAt)
			})
			got := ready[0]
			if got.event.State == "finalize" {
				if err := c.finalize(got.round, got.outcome); err != nil {
					return got.event, err
				}
				if got.round.Explorer {
					e, _, _, err := c.observe(got.round)
					return e, err
				}
				got.event.State = got.outcome.State
			}
			return got.event, nil
		}
		if attention != nil {
			return *attention, nil
		}
		if !active {
			if !refreshed {
				refresh = time.Time{}
				continue
			}
			return roundEvent{Project: c.project, State: "idle"}, nil
		}
		delay := time.Until(deadline)
		if delay <= 0 {
			return roundEvent{Project: c.project, State: "heartbeat"}, nil
		}
		time.Sleep(min(delay, 500*time.Millisecond))
	}
}

func (c roundConfig) finalize(r nativeRound, o result) error {
	unlock, err := roundLock(filepath.Join(r.StateDir, "commit-locks", r.ID))
	if err != nil {
		return err
	}
	defer unlock()
	parts, err := roundStateFields(filepath.Join(c.runs, r.stem()+".state"))
	if err != nil {
		return err
	}
	if parts[3] != c.project {
		return errors.New("round state belongs to another project")
	}
	if parts[0] == "done" {
		return nil
	}
	if err := validateRoundWorktree(r); err != nil {
		return err
	}
	for src, suffix := range map[string]string{"opencode.jsonl": ".jsonl", "opencode.stderr": ".stderr", "runner.log": ".runner.log"} {
		from := filepath.Join(r.StateDir, r.ID, src)
		dst := filepath.Join(c.runs, r.stem()+suffix)
		srcFile, err := os.Open(from)
		if errors.Is(err, os.ErrNotExist) && (src != "opencode.jsonl" || o.State != "completed") {
			err = atomicWrite(dst, nil)
		} else if err == nil {
			err = atomicCopy(dst, srcFile)
			srcFile.Close()
		}
		if err != nil {
			return err
		}
	}
	if r.Explorer {
		if o.State == "completed" {
			published, err := c.publishExplorerAnswer(r)
			if err != nil {
				return err
			}
			if !published {
				o.ExitCode = 1
			}
		}
	} else if o.State != "cancelled" {
		message, err := gitOutput(r.Worktree, "log", "-1", "--format=%B")
		if err != nil {
			return err
		}
		if !strings.Contains("\n"+message+"\n", "\nChaos-Job: "+r.ID+"\n") {
			if _, err := gitOutput(r.Worktree, "add", "-A", "--", ".", ":(exclude,glob)**/.pnpm-store/**"); err != nil {
				return err
			}
			if _, err := gitOutput(r.Worktree, "diff", "--cached", "--quiet", "--", ":(glob)**/.pnpm-store/**"); err != nil {
				return errors.New("inspect staged .pnpm-store files before finalizing")
			}
			staged, err := gitOutput(r.Worktree, "diff", "--cached", "--name-only")
			if err != nil {
				return err
			}
			if staged != "" {
				if _, err := gitOutput(r.Worktree, "commit", "--no-verify", "-m", fmt.Sprintf("wip %s r%d", r.Task, r.Number), "-m", "Chaos-Job: "+r.ID); err != nil {
					return err
				}
			}
		}
		r.Head, err = cleanHead(r.Worktree)
		if err != nil {
			return err
		}
		if err := c.writeRound(r); err != nil {
			return err
		}
	}
	return c.writeState(r, fmt.Sprintf("done %d %d %s", o.ExitCode, max(0, int(o.FinishedAt.Sub(r.Created).Seconds())), c.project))
}

func cleanHead(dir string) (string, error) {
	head, err := gitOutput(dir, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}
	dirty, err := gitOutput(dir, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return "", err
	}
	if dirty != "" {
		return "", errors.New("worktree changed after WIP commit; inspect before recovery")
	}
	return head, nil
}

func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	platform.SuppressConsoleWindow(cmd)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, stderr.String())
	}
	return strings.TrimSpace(string(b)), nil
}

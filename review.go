package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type reviewRecord struct {
	ApprovedHead string  `json:"approved_head,omitempty"`
	Timestamp    string  `json:"ts"`
	Task         string  `json:"task"`
	Round        int     `json:"round"`
	Model        string  `json:"model"`
	Variant      string  `json:"variant"`
	Session      string  `json:"session_id"`
	Duration     int64   `json:"duration_s"`
	Input        int64   `json:"tokens_in"`
	Output       int64   `json:"tokens_out"`
	Cached       int64   `json:"cache_read"`
	Cost         float64 `json:"cost_usd"`
	Filter       string  `json:"filter"`
	Verdict      string  `json:"verdict"`
	Fixes        int     `json:"orchestrator_fixes"`
	ReviewTokens *int    `json:"claude_review_tokens"`
}

type stepUsage struct {
	Cost   float64
	Tokens struct {
		Input, Output int64
		Cache         struct{ Read int64 }
	}
}

// Failed jobs may leave a truncated final event. Keep their review recordable.
func (r *reviewRecord) collect(src io.Reader) error {
	reader := bufio.NewReader(src)
	var first, last int64
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return err
		}
		var event struct {
			Type      string
			Timestamp int64
			SessionID string
			Part      stepUsage
			stepUsage
		}
		if len(bytes.TrimSpace(line)) > 0 {
			if json.Unmarshal(line, &event) != nil {
				fmt.Fprintln(os.Stderr, "ignoring malformed event; usage totals may be incomplete")
			} else {
				if event.SessionID != "" {
					r.Session = event.SessionID
				}
				if event.Timestamp > 0 {
					if first == 0 {
						first = event.Timestamp
					}
					last = event.Timestamp
				}
				if event.Type == "step_finish" {
					usage := event.Part
					if usage == (stepUsage{}) {
						usage = event.stepUsage
					}
					r.Input += usage.Tokens.Input
					r.Output += usage.Tokens.Output
					r.Cached += usage.Tokens.Cache.Read
					r.Cost += usage.Cost
				}
			}
		}
		if err == io.EOF {
			break
		}
	}
	r.Duration = max(0, (last-first)/1000)
	return nil
}

func recordReview(args []string) error {
	data := os.Getenv("ORCH_DATA")
	if data == "" || len(args) < 5 || len(args) > 7 || !roundName.MatchString(args[0]) {
		return errors.New("expected ORCH_DATA and task round filter verdict fixes [review_tokens] [model]")
	}
	n, err := strconv.Atoi(args[1])
	if err != nil || n < 1 {
		return errors.New("invalid round")
	}
	fixes, err := strconv.Atoi(args[4])
	if err != nil || fixes < 0 {
		return errors.New("invalid fixes")
	}
	r := reviewRecord{Timestamp: time.Now().Format(time.RFC3339), Task: args[0], Round: n, Filter: strings.TrimPrefix(args[2], "FILTER: "), Verdict: args[3], Fixes: fixes, Model: "opencode-go/deepseek-v4.1-flash", Variant: getenvDefault("VARIANT", "high")}
	pass := r.Filter == "pass" || (strings.HasPrefix(r.Filter, "pass(") && strings.HasSuffix(r.Filter, ")"))
	if !pass && (!strings.HasPrefix(r.Filter, "fail:") || strings.TrimSpace(r.Filter[5:]) == "") {
		return errors.New("expected pass or fail:<reason>")
	}
	switch r.Verdict {
	case "accepted":
		if !pass || fixes != 0 {
			return errors.New("acceptance requires a passing filter and zero fixes")
		}
	case "changes", "rejected":
	default:
		return errors.New("invalid verdict")
	}
	if len(args) > 5 && args[5] != "" && args[5] != "null" {
		v, err := strconv.Atoi(args[5])
		if err != nil || v < 0 {
			return errors.New("invalid review tokens")
		}
		r.ReviewTokens = &v
	}
	c := roundConfig{runs: filepath.Join(nativePath(data), "runs")}
	stem := roundStem(r.Task, n)
	if len(args) > 6 && args[6] != "" {
		r.Model = args[6]
	} else if round, err := c.readRound(stem); err == nil {
		r.Model = round.Model
	}
	if model, variant, ok := strings.Cut(r.Model, "#"); ok {
		r.Model, r.Variant = model, variant
	}
	if info, err := os.Stat(filepath.Join(c.runs, r.Task+".review.md")); err != nil || !info.Mode().IsRegular() {
		return errors.New("missing review file")
	}
	f, err := os.Open(filepath.Join(c.runs, stem+".jsonl"))
	if err != nil {
		return err
	}
	err = r.collect(f)
	f.Close()
	if err != nil {
		return err
	}
	unlock, err := roundLock(filepath.Join(c.runs, ".locks", "history"))
	if err != nil {
		return err
	}
	defer unlock()
	seen, err := c.reviewed()
	if err != nil {
		return err
	}
	if _, ok := seen[stem]; ok && os.Getenv("LOGREC_ALLOW_DUP") != "1" {
		return errors.New("duplicate review")
	}
	if r.Verdict == "accepted" || (r.Verdict == "changes" && fixes > 0 && pass) {
		round, err := c.readRound(stem)
		if err != nil {
			return err
		}
		fields, err := roundStateFields(filepath.Join(c.runs, stem+".state"))
		if err != nil || fields[0] != "done" || fields[3] != round.Project {
			return errors.New("round is not finalized")
		}
		if fields[1] != "0" && r.Filter != "pass(verified-exit-"+fields[1]+")" {
			return errors.New("record the exact manual verification result")
		}
		spec, err := os.ReadFile(filepath.Join(round.Worktree, ".task", "spec.md"))
		if err != nil || (round.SpecSHA != "" && fmt.Sprintf("%x", sha256.Sum256(spec)) != round.SpecSHA) {
			return errors.New("spec changed since launch")
		}
		head, err := cleanHead(round.Worktree)
		if err != nil {
			return err
		}
		filtered, err := os.ReadFile(filepath.Join(c.runs, stem+".filtered"))
		if err != nil || strings.TrimSpace(string(filtered)) != head {
			return errors.New("run filter.sh on the exact commit before review")
		}
		if fixes == 0 && round.Head != "" && head != round.Head {
			return errors.New("HEAD changed since finalization; review the orchestrator fix explicitly")
		}
		r.ApprovedHead = head
	}
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(c.runs, "log.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = log.Write(append(line, '\n'))
	closeErr := log.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	fmt.Println(string(line))
	return nil
}

// The integration script merges this immutable commit, never a moving branch.
func approvedHead(args []string) error {
	if len(args) != 3 || os.Getenv("ORCH_DATA") == "" {
		return errors.New("expected project repo round")
	}
	c := roundConfig{runs: filepath.Join(nativePath(os.Getenv("ORCH_DATA")), "runs")}
	stem := args[2]
	if !roundName.MatchString(stem) {
		return errors.New("invalid round")
	}
	r, err := c.readRound(stem)
	if err != nil {
		return err
	}
	if r.Project != args[0] || r.Repo != args[1] || r.Explorer {
		return errors.New("round identity mismatch")
	}
	seen, err := c.reviewed()
	if err != nil {
		return err
	}
	head, err := cleanHead(r.Worktree)
	if err != nil {
		return err
	}
	if seen[stem] != head {
		return errors.New("no matching reviewed commit; filter and review this HEAD first")
	}
	fmt.Println(head)
	return nil
}

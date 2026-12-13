package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWaitSkipsReviewedHistory(t *testing.T) {
	c := roundConfig{runs: t.TempDir(), project: "demo"}
	r := nativeRound{Task: "closed", Number: 1, Project: c.project, ID: "0123456789abcdef01234567", Worktree: "archived", StateDir: filepath.Join(c.runs, "archived")}
	if err := c.writeRound(r); err != nil {
		t.Fatal(err)
	}
	if err := c.writeState(r, "done 0 1 demo"); err != nil {
		t.Fatal(err)
	}
	history := filepath.Join(c.runs, "log.jsonl")
	if err := os.WriteFile(history, []byte(`{"task":"closed","round":1}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := c.waitAny(time.Second)
	if err != nil || e.State != "idle" {
		t.Fatalf("archived state should not be needed: %+v %v", e, err)
	}
	if err := os.WriteFile(history, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.waitAny(0); err == nil {
		t.Fatal("corrupt history silently ignored")
	}
}

func TestDoctorPreservesIncompleteLaunch(t *testing.T) {
	c := roundConfig{runs: t.TempDir(), state: t.TempDir(), project: "demo"}
	r := nativeRound{Task: "draft", Number: 1}
	if err := c.writeState(r, "starting 99 100 demo"); err != nil {
		t.Fatal(err)
	}
	findings, err := c.diagnose()
	if err != nil || len(findings) != 1 || !strings.Contains(findings[0], "incomplete launch") {
		t.Fatalf("%v %v", findings, err)
	}
	if _, err := os.Stat(filepath.Join(c.runs, "draft.r1.state")); err != nil {
		t.Fatal(err)
	}
}

func TestReviewUsageOnlyCountsFinishedSteps(t *testing.T) {
	var r reviewRecord
	err := r.collect(strings.NewReader(`{"type":"tool_use","cost":20,"timestamp":1000}
{"type":"step_finish","sessionID":"s","timestamp":3000,"part":{"cost":0.5,"tokens":{"input":9,"output":4,"cache":{"read":7}}}}
{"type":"step_finish","cost":0.25,"tokens":{"input":1}}
`))
	if err != nil || r.Cost != 0.75 || r.Input != 10 || r.Output != 4 || r.Cached != 7 || r.Duration != 2 || r.Session != "s" {
		t.Fatalf("%+v %v", r, err)
	}
}

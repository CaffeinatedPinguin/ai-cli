package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Avoid opening old transcripts, requests and outcomes during the polling loop.
func (c roundConfig) pendingRounds() ([]nativeRound, map[string]string, error) {
	list, err := c.rounds()
	if err != nil {
		return nil, nil, err
	}
	reviewed, err := c.reviewed()
	if err != nil {
		return nil, nil, err
	}
	pending := list[:0]
	for _, r := range list {
		if _, ok := reviewed[r.stem()]; r.Explorer || ok {
			fields, err := roundStateFields(filepath.Join(c.runs, r.stem()+".state"))
			if err == nil && fields[0] == "done" && fields[3] == c.project {
				continue
			}
		}
		pending = append(pending, r)
	}
	return pending, reviewed, nil
}

// Locks may belong to another project or a live process. Never remove them here.
func (c roundConfig) diagnose() ([]string, error) {
	findings := []string{}
	for _, dir := range []string{filepath.Join(c.runs, ".locks"), filepath.Join(c.state, "commit-locks")} {
		entries, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			lock := filepath.Join(dir, entry.Name())
			owner, _ := os.ReadFile(filepath.Join(lock, "owner"))
			findings = append(findings, fmt.Sprintf("lock %s owner=%s; verify owner before recovery", lock, strings.TrimSpace(string(owner))))
		}
	}
	entries, err := os.ReadDir(c.runs)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".state") {
			continue
		}
		parts, err := roundStateFields(filepath.Join(c.runs, name))
		if err != nil {
			findings = append(findings, err.Error())
			continue
		}
		if parts[3] != c.project || parts[0] == "done" {
			continue
		}
		stem := strings.TrimSuffix(name, ".state")
		r, err := c.readRound(stem)
		if err != nil || r.ID == "" {
			findings = append(findings, stem+": incomplete launch; inspect locks and retry the identical launch")
			continue
		}
		e, _, _, err := c.observe(r)
		if err != nil {
			findings = append(findings, stem+": "+err.Error())
			continue
		}
		switch e.State {
		case "finalize":
			findings = append(findings, stem+": finalize with round wait-any")
		case "lost", "unknown", "recover":
			findings = append(findings, stem+": "+e.State+"; inspect runner and worktree before retrying")
		}
	}
	return findings, nil
}

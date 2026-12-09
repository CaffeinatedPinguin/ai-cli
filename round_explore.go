package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (c roundConfig) prepareExplorer(r *nativeRound) error {
	question := filepath.Join(c.specs, "q", r.Task+".md")
	input, err := os.ReadFile(question)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(input)) == "" {
		return errors.New("explorer question is empty")
	}
	if _, err := os.Stat(filepath.Join(c.runs, r.Task+".answer.md")); err == nil {
		return errors.New("an answer already exists for this question ID")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	profile := filepath.Join(filepath.Dir(c.tools), "agents", "opencode", "explorer.md")
	if _, err := os.Stat(profile); err != nil {
		return err
	}
	repo := filepath.Join(c.root, r.Repo)
	if _, err := os.Stat(r.Worktree); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(r.Worktree), 0700); err != nil {
			return err
		}
		if _, err := gitOutput(repo, "worktree", "add", "--detach", r.Worktree, c.base); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := validateRoundWorktree(*r); err != nil {
		return err
	}
	r.ExplorerHead, err = gitOutput(r.Worktree, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if err := ensureRoundExclude(r.Worktree); err != nil {
		return err
	}
	for _, name := range []string{".task/q-" + r.Task + ".md", ".opencode/agents/explorer.md"} {
		if _, err := gitOutput(r.Worktree, "check-ignore", "-q", "--", name); err != nil {
			return fmt.Errorf("explorer metadata path must be ignored: %s", name)
		}
	}
	d := filepath.Join(r.Worktree, ".task")
	agents := filepath.Join(r.Worktree, ".opencode", "agents")
	for _, dir := range []string{d, agents} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(filepath.Join(d, "answer-"+r.Task+".md")); err == nil {
		return errors.New("explorer worktree already contains an answer; inspect the saved worktree")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := copyRoundFile(profile, filepath.Join(agents, "explorer.md"), false); err != nil {
		return err
	}
	if err := atomicWrite(filepath.Join(d, "q-"+r.Task+".md"), input); err != nil {
		return err
	}
	if err := copyRoundFile(filepath.Join(c.specs, "common", "context.md"), filepath.Join(d, "context.md"), true); err != nil {
		return err
	}
	prompt := fmt.Sprintf("Odpowiedz na pytanie w .task/q-%s.md, z opcjonalnym kontekstem .task/context.md. Zapisz odpowiedź wyłącznie w .task/answer-%s.md.\n[ctx] date=%s tool=opencode model=%s role=explorer q=%s\n",
		r.Task, r.Task, time.Now().Format(time.DateOnly), r.Model, r.Task)
	return atomicWrite(r.Prompt, []byte(prompt))
}

func (c roundConfig) publishExplorerAnswer(r nativeRound) (bool, error) {
	head, err := gitOutput(r.Worktree, "rev-parse", "HEAD")
	if err != nil {
		return false, err
	}
	if r.ExplorerHead == "" || head != r.ExplorerHead {
		return false, nil
	}
	dirty, err := gitOutput(r.Worktree, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return false, err
	}
	if dirty != "" {
		return false, nil
	}
	// The profile allows the answer only. Refuse symlinks and empty or missing answers on publication.
	src := filepath.Join(r.Worktree, ".task", "answer-"+r.Task+".md")
	info, err := os.Lstat(src)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	data, err := readStateFile(src)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(string(data)) == "" {
		return false, nil
	}
	return true, atomicWrite(filepath.Join(c.runs, r.Task+".answer.md"), data)
}

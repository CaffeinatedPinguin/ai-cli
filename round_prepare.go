package main

import (
	"bufio"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func loadRoundConfig(project, data, tools, state string, launch bool) (roundConfig, error) {
	var c roundConfig
	data, err := filepath.Abs(nativePath(data))
	if err != nil {
		return c, err
	}
	if tools == "" {
		tools = filepath.Join(filepath.Dir(data), "ai", "orchestration")
	}
	tools, err = filepath.Abs(nativePath(tools))
	if err != nil {
		return c, err
	}
	c = roundConfig{project: project, data: data, tools: tools, runs: filepath.Join(data, "runs"),
		specs: filepath.Join(data, "specs", project), root: filepath.Dir(filepath.Dir(tools)),
		base: "main", maxParallel: 8, testTimeout: 900, roundTimeout: time.Hour}
	if state == "" {
		state = filepath.Join(c.runs, ".chaos-state")
	}
	c.state, err = filepath.Abs(nativePath(state))
	if err != nil {
		return c, err
	}
	if info, err := os.Stat(c.specs); err != nil || !info.IsDir() {
		return c, fmt.Errorf("project specs not found: %s", c.specs)
	}
	if !launch {
		return c, os.MkdirAll(c.runs, 0700)
	}
	f, err := os.Open(filepath.Join(c.specs, "common", "project.env"))
	if err == nil {
		defer f.Close()
		lines := bufio.NewScanner(f)
		for lines.Scan() {
			line := strings.TrimSpace(lines.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			key, value, ok := strings.Cut(line, "=")
			if !ok {
				return c, fmt.Errorf("expected static NAME=value in project.env: %q", line)
			}
			value = strings.TrimSpace(value)
			if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[0] == value[len(value)-1] {
				value = value[1 : len(value)-1]
			}
			if value == "" || strings.ContainsAny(value, "$\x60;|<>&") {
				return c, fmt.Errorf("project.env value for %s must be static", key)
			}
			switch key {
			case "ROOT":
				c.root = nativePath(value)
			case "BASE_REF":
				c.base = value
			case "MAX_PARALLEL", "TEST_TIMEOUT", "ROUND_TIMEOUT":
				n, err := strconv.Atoi(value)
				if err != nil || n < 0 || (n == 0 && key != "ROUND_TIMEOUT") || n > int((1<<63-1)/int64(time.Second)) {
					return c, fmt.Errorf("invalid seconds or count for %s", key)
				}
				switch key {
				case "MAX_PARALLEL":
					c.maxParallel = n
				case "TEST_TIMEOUT":
					c.testTimeout = n
				case "ROUND_TIMEOUT":
					c.roundTimeout = time.Duration(n) * time.Second
				}
			default:
				return c, fmt.Errorf("unsupported project.env setting %q", key)
			}
		}
		if err := lines.Err(); err != nil {
			return c, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return c, err
	}
	if !filepath.IsAbs(c.root) {
		return c, errors.New("ROOT must be absolute")
	}
	c.base = getenvDefault("BASE_REF_OVERRIDE", c.base)
	if strings.HasPrefix(c.base, "-") {
		return c, errors.New("invalid Git base ref")
	}
	return c, os.MkdirAll(c.runs, 0700)
}

func nativePath(value string) string {
	if runtime.GOOS == "windows" && len(value) >= 3 && value[0] == '/' && value[2] == '/' &&
		(value[1] >= 'a' && value[1] <= 'z' || value[1] >= 'A' && value[1] <= 'Z') {
		value = value[1:2] + ":" + value[2:]
	}
	return filepath.Clean(value)
}

func (c roundConfig) readSpec(r *nativeRound) ([]byte, error) {
	task := r.Task
	if r.SpecVersion > 0 {
		return os.ReadFile(filepath.Join(c.specs, fmt.Sprintf("%s.v%d.md", task, r.SpecVersion)))
	}
	entries, err := os.ReadDir(c.specs)
	if err != nil {
		return nil, err
	}
	latest, name := 0, ""
	for _, entry := range entries {
		f := entry.Name()
		if !strings.HasPrefix(f, task+".v") || !strings.HasSuffix(f, ".md") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(f, task+".v"), ".md"))
		if err == nil && n > latest {
			latest, name = n, f
		}
	}
	if name == "" {
		return nil, fmt.Errorf("no versioned spec for %s", task)
	}
	r.SpecVersion = latest
	return os.ReadFile(filepath.Join(c.specs, name))
}

var specComment = regexp.MustCompile(" (\\(|—|--).*$")

func lintRoundSpec(spec []byte) error {
	var allow, deny []string
	var section string
	forbid := false
	for _, line := range strings.Split(strings.ReplaceAll(string(spec), "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "## ") {
			section = ""
			switch {
			case strings.HasPrefix(line, "## Pliki dozwolone"):
				section = "allow"
			case strings.HasPrefix(line, "## Pliki zakazane"):
				section = "deny"
				forbid = true
			}
		}
		if section == "" || !strings.HasPrefix(line, "- ") {
			continue
		}
		line = specComment.ReplaceAllString(line[2:], "")
		line = strings.NewReplacer("\x60", "", ",", " ").Replace(line)
		for _, glob := range strings.Fields(line) {
			if !strings.ContainsAny(glob, "/.*") && !strings.Contains("|Dockerfile|Containerfile|Makefile|Jenkinsfile|Procfile|LICENSE|", "|"+glob+"|") {
				continue
			}
			if section == "allow" {
				allow = append(allow, glob)
			} else {
				deny = append(deny, glob)
			}
		}
	}
	if len(allow) == 0 || !forbid {
		return errors.New("spec requires an allowlist and a forbidden paths section")
	}
	for _, a := range allow {
		for _, d := range deny {
			// Bash matches these spec globs across slash boundaries, unlike path.Match.
			match, err := path.Match(strings.ReplaceAll(d, "/", "\x01"), strings.ReplaceAll(a, "/", "\x01"))
			if err != nil {
				return fmt.Errorf("invalid deny glob %s: %w", d, err)
			}
			if match {
				return fmt.Errorf("spec overlap: %s is forbidden by %s", a, d)
			}
		}
	}
	return nil
}

func validateRoundWorktree(r nativeRound) error {
	root := filepath.Dir(filepath.Dir(r.Worktree))
	expectedBranch := "task/" + r.Task
	if r.Explorer {
		// Explorer worktrees live under ROOT/_wt/.explore/<repo>/<project>/<question>.
		root = filepath.Dir(filepath.Dir(filepath.Dir(root)))
		expectedBranch = ""
	}
	common, err := gitOutput(filepath.Join(root, r.Repo), "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	wtCommon, err := gitOutput(r.Worktree, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	top, err := gitOutput(r.Worktree, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	branch, err := gitOutput(r.Worktree, "branch", "--show-current")
	if err != nil {
		return err
	}
	if !sameFile(common, wtCommon) || !sameFile(top, r.Worktree) || branch != expectedBranch {
		return errors.New("worktree identity or branch does not match the round")
	}
	return nil
}

func sameFile(a, b string) bool {
	aa, ea := os.Stat(a)
	bb, eb := os.Stat(b)
	return ea == nil && eb == nil && os.SameFile(aa, bb)
}

func copyRoundFile(src, dst string, optional bool) error {
	b, err := os.ReadFile(src)
	if optional && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return atomicWrite(dst, b)
}

// renderWorker keeps permissions and agent settings in the shared profile.
// The ai-cli file is appended only after its frontmatter as plain prompt text.
func renderWorker(root string) ([]byte, error) {
	basePath := filepath.Join(root, "ai", "agents", "opencode", "worker.md")
	addonPath := filepath.Join(root, "ai-cli", "agents", "opencode", "worker-extra.md")
	base, err := os.ReadFile(basePath)
	if err != nil {
		return nil, fmt.Errorf("shared worker profile %s: %w", basePath, err)
	}
	addon, err := os.ReadFile(addonPath)
	if err != nil {
		return nil, fmt.Errorf("ai-cli worker addition %s: %w", addonPath, err)
	}
	text := strings.ReplaceAll(string(base), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") || !strings.Contains(text[4:], "\n---\n") {
		return nil, fmt.Errorf("shared worker profile %s has invalid frontmatter", basePath)
	}
	return append(append(base, []byte("\n\n")...), addon...), nil
}

func (c roundConfig) prepare(r *nativeRound) error {
	common := filepath.Join(c.specs, "common")
	gate := filepath.Join(common, "test-"+r.Repo+".sh")
	if _, err := os.Stat(gate); errors.Is(err, os.ErrNotExist) {
		gate = filepath.Join(common, "test.sh")
	}
	worker, err := renderWorker(c.root)
	if err != nil {
		return err
	}
	wrapper := filepath.Join(c.tools, "scripts", "gate-run.sh")
	for _, p := range []string{gate, wrapper} {
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			return fmt.Errorf("required file missing: %s", p)
		}
	}
	d := filepath.Join(r.Worktree, ".task")
	if r.Number == 1 {
		spec, err := c.readSpec(r)
		if err != nil {
			return err
		}
		if err := lintRoundSpec(spec); err != nil {
			return err
		}
		if _, err := os.Stat(r.Worktree); errors.Is(err, os.ErrNotExist) {
			if _, err := gitOutput(filepath.Join(c.root, r.Repo), "worktree", "add", "-b", "task/"+r.Task, r.Worktree, c.base); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if err := validateRoundWorktree(*r); err != nil {
			return err
		}
		if err := os.MkdirAll(d, 0700); err != nil {
			return err
		}
		old, err := os.ReadFile(filepath.Join(d, "spec.md"))
		if err == nil && string(old) != string(spec) {
			return errors.New("existing worktree uses a different spec")
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := atomicWrite(filepath.Join(d, "spec.md"), spec); err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(d, "base")); errors.Is(err, os.ErrNotExist) {
			base, err := gitOutput(r.Worktree, "rev-parse", "HEAD")
			if err != nil {
				return err
			}
			if err := atomicWrite(filepath.Join(d, "base"), []byte(base+"\n")); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if err := copyRoundFile(filepath.Join(common, "context.md"), filepath.Join(d, "context.md"), true); err != nil {
			return err
		}
		if err := copyReferenceTree(filepath.Join(c.specs, "ref", r.Task), filepath.Join(d, "ref")); err != nil {
			return err
		}
	} else {
		previous := roundStem(r.Task, r.Number-1)
		f, err := roundStateFields(filepath.Join(c.runs, previous+".state"))
		if err != nil || f[0] != "done" || f[3] != c.project {
			return errors.New("previous round must be finalized first")
		}
		if err := validateRoundWorktree(*r); err != nil {
			return err
		}
		prev, err := c.readRound(previous)
		if err != nil {
			return err
		}
		if prev.Project != c.project || prev.Repo != r.Repo || prev.Explorer || prev.ID == "" || !sameFile(prev.Worktree, r.Worktree) {
			return errors.New("previous round identity mismatch")
		}
		outcome, done, err := readOutcome(prev.StateDir, prev.ID)
		if err != nil {
			return err
		}
		if !done || strings.TrimSpace(outcome.Session) == "" {
			return errors.New("previous round has no confirmed session; inspect its result or launch a new task")
		}
		r.Session = outcome.Session
		if r.SpecVersion == 0 {
			r.SpecVersion = prev.SpecVersion
		}
		if r.SpecVersion < prev.SpecVersion {
			return errors.New("spec version cannot go backwards")
		}
		if r.SpecVersion == prev.SpecVersion {
			r.SpecSHA = prev.SpecSHA
		} else {
			updated, err := c.readSpec(r)
			if err != nil {
				return err
			}
			if err := lintRoundSpec(updated); err != nil {
				return err
			}
			if err := atomicWrite(filepath.Join(d, "spec.md"), updated); err != nil {
				return err
			}
		}
	}
	agents := filepath.Join(r.Worktree, ".opencode", "agents")
	if err := os.MkdirAll(agents, 0700); err != nil {
		return err
	}
	if err := ensureRoundExclude(r.Worktree); err != nil {
		return err
	}
	for _, f := range []string{".task/spec.md", ".opencode/agents/worker.md"} {
		if _, err := gitOutput(r.Worktree, "check-ignore", "-q", "--", f); err != nil {
			return fmt.Errorf("orchestration path must be ignored: %s", f)
		}
	}
	worker = []byte(strings.ReplaceAll(string(worker), "timeout 900 bash .task/test.sh", fmt.Sprintf("timeout %d bash .task/test.sh", c.testTimeout)))
	if err := atomicWrite(filepath.Join(agents, "worker.md"), worker); err != nil {
		return err
	}
	for from, to := range map[string]string{gate: filepath.Join(d, "gate.sh"), wrapper: filepath.Join(d, "test.sh")} {
		if err := copyRoundFile(from, to, false); err != nil {
			return err
		}
	}
	env := "GATE_CACHE=" + shellQuote(filepath.ToSlash(filepath.Join(c.runs, "gate-cache"))) +
		"\nGATE_LOG=" + shellQuote(filepath.ToSlash(filepath.Join(c.runs, "gates.jsonl"))) +
		"\nGATE_DEPS_PATHS=" + shellQuote(filepath.ToSlash(filepath.Join(c.specs, "gates"))+"\n"+filepath.ToSlash(common)) +
		"\nGATE_PROJECT=" + shellQuote(c.project) + "\nGATE_NAME=" + shellQuote(r.Task) + "\n"
	if err := atomicWrite(filepath.Join(d, "gate.env"), []byte(env)); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(d, "full.count")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	feedback := fmt.Sprintf("%s.feedback.r%d.md", r.Task, r.Number)
	localFeedback := fmt.Sprintf("feedback.r%d.md", r.Number)
	if err := copyRoundFile(filepath.Join(c.specs, feedback), filepath.Join(d, localFeedback), true); err != nil {
		return err
	}
	spec, err := os.ReadFile(filepath.Join(d, "spec.md"))
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(d, "base")); err != nil {
		return err
	}
	checksum := fmt.Sprintf("%x", sha256.Sum256(spec))
	if r.SpecSHA != "" && checksum != r.SpecSHA {
		return errors.New("local spec differs from previous round; restore it or select a newer --spec-version")
	}
	r.SpecSHA = checksum
	if err := atomicWrite(filepath.Join(d, "spec.sha"), []byte(checksum+"\n")); err != nil {
		return err
	}
	prompt := fmt.Sprintf("Przeczytaj .task/spec.md i opcjonalny .task/context.md. Wykonaj zadanie. Iteruj na timeout %d bash .task/test.sh fast. Pełną bramkę wykonaj na końcu, najwyżej dwa razy. Uzupełnij .task/report.md.", c.testTimeout)
	if r.SpecVersion > 0 {
		prompt += fmt.Sprintf(" Obowiązuje spec v%d, sprawdź ponownie zakres i kryteria.", r.SpecVersion)
	}
	if _, err := os.Stat(filepath.Join(d, localFeedback)); err == nil {
		prompt += " Najpierw przeczytaj .task/" + localFeedback + " i popraw zgłoszone problemy."
	}
	prompt += fmt.Sprintf("\n[ctx] date=%s tool=opencode model=%s role=worker task=%s round=%d spec=%s branch=task/%s\n",
		time.Now().Format(time.DateOnly), r.Model, r.Task, r.Number, checksum, r.Task)
	// Keep the previous report for diagnostics, outside the acceptance path.
	report := filepath.Join(d, "report.md")
	if info, err := os.Lstat(report); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("unexpected report file type")
		}
		archive, err := os.CreateTemp(c.runs, r.stem()+".prior-report-*.md")
		if err != nil {
			return err
		}
		archive.Close()
		if err := copyRoundFile(report, archive.Name(), false); err != nil {
			return err
		}
		if err := os.Remove(report); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return atomicWrite(r.Prompt, []byte(prompt))
}

func ensureRoundExclude(worktree string) error {
	exclude, err := gitOutput(worktree, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	old, err := os.ReadFile(exclude)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	newContent := string(old)
	for _, line := range []string{".task/", ".opencode/", ".pnpm-store/"} {
		if !strings.Contains("\n"+strings.ReplaceAll(newContent, "\r\n", "\n")+"\n", "\n"+line+"\n") {
			newContent = strings.TrimRight(newContent, "\r\n") + "\n" + line + "\n"
		}
	}
	if string(old) == newContent {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(exclude), 0700); err != nil {
		return err
	}
	return atomicWrite(exclude, []byte(newContent))
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func copyReferenceTree(src, dest string) error {
	if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("reference must be a regular file: %s", p)
		}
		return copyRoundFile(p, target, false)
	})
}

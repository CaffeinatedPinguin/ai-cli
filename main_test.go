package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/CaffeinatedPinguin/ai-cli/internal/platform"
)

// The test binary also acts as a fake OpenCode executable, with no network or credentials.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "timeout-child" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "run" {
		if path := os.Getenv("CHAOS_TIMEOUT_CHILD_FILE"); path != "" {
			child := exec.Command(os.Args[0], "timeout-child")
			platform.SuppressConsoleWindow(child)
			if err := child.Start(); err != nil {
				os.Exit(2)
			}
			pid := child.Process.Pid
			if err := os.WriteFile(path, []byte(strconv.Itoa(pid)+" "+platform.ProcessIdentity(pid)), 0600); err != nil {
				_ = child.Process.Kill()
				os.Exit(2)
			}
			time.Sleep(time.Minute)
			os.Exit(0)
		}
		if path := os.Getenv("CHAOS_FAKE_ARGS_FILE"); path != "" {
			_ = os.WriteFile(path, []byte(strings.Join(os.Args[2:], " ")), 0600)
		}
		_, _ = os.Stdout.WriteString("{\"type\":\"text\",\"sessionID\":\"ses_test\"}\n")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestRoundTimeoutStopsWorkerAndChild(t *testing.T) {
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	otherWorker := exec.Command(self, "timeout-child")
	platform.SuppressConsoleWindow(otherWorker)
	if err := otherWorker.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = otherWorker.Process.Kill()
		_ = otherWorker.Wait()
	})
	otherPID := otherWorker.Process.Pid
	otherIdentity := platform.ProcessIdentity(otherPID)
	if otherIdentity == "" {
		t.Fatal("cannot read independent worker identity")
	}
	childFile := filepath.Join(dir, "child")
	t.Setenv("CHAOS_TIMEOUT_CHILD_FILE", childFile)
	j := job{ID: "0123456789abcdef01234567", Dir: dir, OpenCode: self, Prompt: "timeout probe", Timeout: 2 * time.Second}
	data, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "job.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	runErr := runJob(dir)
	child, err := os.ReadFile(childFile)
	if err != nil {
		t.Fatalf("child did not start: %v; worker result: %v", err, runErr)
	}
	fields := strings.Fields(string(child))
	if len(fields) != 2 {
		t.Fatalf("missing child identity: %q", child)
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil || pid <= 0 {
		t.Fatalf("invalid child PID: %s", fields[0])
	}
	t.Cleanup(func() {
		if platform.ProcessStatus(pid, fields[1]) == "alive" {
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
				_ = p.Release()
			}
		}
	})
	for until := time.Now().Add(2 * time.Second); time.Now().Before(until); {
		if platform.ProcessStatus(pid, fields[1]) == "dead" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if platform.ProcessStatus(pid, fields[1]) != "dead" {
		t.Fatal("worker child survived the execution deadline")
	}
	if platform.ProcessStatus(otherPID, otherIdentity) != "alive" {
		t.Fatal("execution deadline stopped an independent worker")
	}
	record, err := os.ReadFile(filepath.Join(dir, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := decodeResult(record, j.ID)
	if err != nil || result.State != "failed" || result.ExitCode != 124 || runErr == nil {
		t.Fatalf("expected failed timeout 124, got %+v, decode=%v run=%v", result, err, runErr)
	}
}

func TestRunJobWritesResultAndLog(t *testing.T) {
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	argsPath := filepath.Join(dir, "fake-args.txt")
	t.Setenv("CHAOS_FAKE_ARGS_FILE", argsPath)
	j := job{ID: "0123456789abcdef01234567", Dir: dir, OpenCode: self, Agent: "build", Title: "regression title", Session: "ses_previous", Prompt: "test"}
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "job.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	if err := runJob(dir); err != nil {
		t.Fatal(err)
	}
	var got result
	b, err = os.ReadFile(filepath.Join(dir, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != j.ID || got.State != "completed" || got.ExitCode != 0 {
		t.Fatalf("unexpected result: %+v", got)
	}
	b, err = os.ReadFile(filepath.Join(dir, "opencode.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "ses_test") {
		t.Fatalf("missing output: %s", b)
	}
	args, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"--agent build", "--title regression title", "--session ses_previous"} {
		if !strings.Contains(string(args), expected) {
			t.Fatalf("missing %q in OpenCode args: %s", expected, args)
		}
	}
}

func TestRunJobWritesFailureWhenExecutableMissing(t *testing.T) {
	dir := t.TempDir()
	j := job{ID: "0123456789abcdef01234567", Dir: dir, OpenCode: filepath.Join(dir, "missing"), Prompt: "test"}
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "job.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	if err := runJob(dir); err == nil {
		t.Fatal("expected process start error")
	}
	b, err = os.ReadFile(filepath.Join(dir, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got result
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.State != "failed" || got.ExitCode != -1 || got.Error == "" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestWaitAnyReturnsAlreadyFinishedJob(t *testing.T) {
	root := t.TempDir()
	ids := []string{"0123456789abcdef01234567", "abcdef0123456789abcdef01"}
	for _, id := range ids {
		dir := filepath.Join(root, id)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "job.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	b, err := json.Marshal(result{ID: ids[1], State: "completed", ExitCode: 0})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ids[1], "result.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdout
	os.Stdout = writer
	err = status([]string{"--state", root, "--id", strings.Join(ids, ","), "--timeout", "2s"}, true)
	os.Stdout = previous
	_ = writer.Close()
	output, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	if readErr != nil {
		t.Fatal(readErr)
	}
	var got result
	if err := json.Unmarshal(output, &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != ids[1] {
		t.Fatalf("expected %s, got %+v", ids[1], got)
	}
}

func TestWaitAnyChoosesEarliestFinishedAt(t *testing.T) {
	root := t.TempDir()
	ids := []string{"0123456789abcdef01234567", "abcdef0123456789abcdef01"}
	for i, id := range ids {
		dir := filepath.Join(root, id)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "job.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		finished := time.Date(2026, 1, 1, 0, 0, i+1, 0, time.UTC)
		b, _ := json.Marshal(result{ID: id, State: "completed", ExitCode: 0, FinishedAt: finished})
		if err := os.WriteFile(filepath.Join(dir, "result.json"), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	got := captureStatus(t, root, ids)
	if got.ID != ids[0] {
		t.Fatalf("expected earliest completion %s, got %+v", ids[0], got)
	}
}

func TestMissingStateAndOldJobRemainUnknown(t *testing.T) {
	root := t.TempDir()
	id := "0123456789abcdef01234567"
	dir := filepath.Join(root, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "job.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	_, done, err := readOutcome(root, id)
	if err != nil || done {
		t.Fatalf("old job should remain unknown, done=%v err=%v", done, err)
	}
}

func TestSessionIDReadsTopLevelOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	content := "{\"type\":\"text\",\"sessionID\":\"ses_top\",\"text\":\"{\\\"sessionID\\\":\\\"fake\\\"}\"}\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if got := readSessionID(path); got != "ses_top" {
		t.Fatalf("expected top-level session ID, got %q", got)
	}
}

func TestIdempotencyRequestMustMatch(t *testing.T) {
	original := job{Dir: "/work", OpenCode: "opencode", Agent: "build", Title: "task", Model: "m/x", Session: "ses_1", Prompt: "do it", Key: "task-1"}
	if !sameRequest(original, original) {
		t.Fatal("identical request should be reusable")
	}
	changed := original
	changed.Prompt = "different task"
	if sameRequest(original, changed) {
		t.Fatal("same key must not reuse a different prompt")
	}
}

func TestStalePendingIsUnknownWithoutWritingResult(t *testing.T) {
	root := t.TempDir()
	id := "0123456789abcdef01234567"
	dir := filepath.Join(root, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "job.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	state := jobState{ID: id, State: "pending", CreatedAt: time.Now().Add(-time.Minute)}
	b, _ := json.Marshal(state)
	if err := os.WriteFile(filepath.Join(dir, "state.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	out, done, err := readOutcome(root, id)
	if err != nil || !done || out.State != "unknown" {
		t.Fatalf("expected unknown outcome, got %+v done=%v err=%v", out, done, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "result.json")); !os.IsNotExist(err) {
		t.Fatal("status recovery must not persist a fabricated result")
	}
}

func TestStatusListsWorktreeAndIdempotencyKey(t *testing.T) {
	root := t.TempDir()
	id := "0123456789abcdef01234567"
	dir := filepath.Join(root, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	j, _ := json.Marshal(job{ID: id, Dir: "C:/worktrees/task", Key: "task-key", Title: "task title"})
	if err := os.WriteFile(filepath.Join(dir, "job.json"), j, 0600); err != nil {
		t.Fatal(err)
	}
	s, _ := json.Marshal(jobState{ID: id, State: "pending", CreatedAt: time.Now().UTC()})
	if err := os.WriteFile(filepath.Join(dir, "state.json"), s, 0600); err != nil {
		t.Fatal(err)
	}
	badID := "abcdef0123456789abcdef01"
	badDir := filepath.Join(root, badID)
	if err := os.Mkdir(badDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "job.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdout
	os.Stdout = writer
	err = status([]string{"--state", root}, false)
	os.Stdout = previous
	_ = writer.Close()
	output, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	if readErr != nil {
		t.Fatal(readErr)
	}
	var jobs []jobSummary
	if err := json.Unmarshal(output, &jobs); err != nil {
		t.Fatal(err)
	}
	validOK, badReported := false, false
	for _, listed := range jobs {
		if listed.ID == id && listed.Worktree == "C:/worktrees/task" && listed.Key == "task-key" {
			validOK = true
		}
		if listed.ID == badID && listed.State == "unknown" && listed.Error != "" {
			badReported = true
		}
	}
	if len(jobs) != 2 || !validOK || !badReported {
		t.Fatalf("unexpected listed jobs: %+v", jobs)
	}
}

func captureStatus(t *testing.T, root string, ids []string) result {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdout
	os.Stdout = writer
	err = status([]string{"--state", root, "--id", strings.Join(ids, ",")}, true)
	os.Stdout = previous
	_ = writer.Close()
	output, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	if readErr != nil {
		t.Fatal(readErr)
	}
	var got result
	if err := json.Unmarshal(output, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func captureStdout(t *testing.T, run func() error) (string, error) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdout
	os.Stdout = writer
	err = run()
	os.Stdout = previous
	_ = writer.Close()
	output, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	return string(output), err
}

func TestMachineOutputFormatsValidateFields(t *testing.T) {
	const id = "0123456789abcdef01234567"
	got, err := captureStdout(t, func() error { return writeStart("id", map[string]any{"id": id}) })
	if err != nil || got != id+"\n" {
		t.Fatalf("start id output=%q err=%v", got, err)
	}
	got, err = captureStdout(t, func() error { return writeStart("json", map[string]any{"id": id}) })
	if err != nil {
		t.Fatal(err)
	}
	var response map[string]string
	if err := json.Unmarshal([]byte(got), &response); err != nil || response["id"] != id {
		t.Fatalf("default JSON output changed: %q err=%v", got, err)
	}
	got, err = captureStdout(t, func() error { return writeFields(result{ID: id, State: "completed", ExitCode: 0}) })
	if err != nil || got != id+"\tcompleted\t0\n" {
		t.Fatalf("fields output=%q err=%v", got, err)
	}
	for _, bad := range []result{{ID: id, State: "maybe"}, {ID: "short", State: "pending"}} {
		got, err = captureStdout(t, func() error { return writeFields(bad) })
		if err == nil || got != "" {
			t.Fatalf("invalid machine fields emitted %q, err=%v", got, err)
		}
	}
}

func TestStatusFieldsRejectMalformedStateJSON(t *testing.T) {
	root := t.TempDir()
	id := "0123456789abcdef01234567"
	dir := filepath.Join(root, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "job.json"), []byte(`{"id":"`+id+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"id":"`+id+`","state":}`), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := captureStdout(t, func() error { return status([]string{"--state", root, "--id", id, "--format", "fields"}, false) })
	if err == nil || got != "" {
		t.Fatalf("malformed state emitted machine fields %q, err=%v", got, err)
	}
}

func TestStatusFieldsRequireSingleJobID(t *testing.T) {
	got, err := captureStdout(t, func() error { return status([]string{"--state", t.TempDir(), "--format", "fields"}, false) })
	if err == nil || got != "" {
		t.Fatalf("fields without --id emitted %q, err=%v", got, err)
	}
}

func TestIncompleteTerminalResultDoesNotBecomeSuccess(t *testing.T) {
	const id = "0123456789abcdef01234567"
	for _, data := range []string{
		`{"id":"` + id + `","state":"completed"}`,
		`{"id":"` + id + `","state":"completed","exit_code":null}`,
		`{"id":"` + id + `","state":"failed","exit_code":0}`,
		`{"id":"` + id + `","state":"completed","exit_code":1}`,
	} {
		if _, err := decodeResult([]byte(data), id); err == nil {
			t.Fatalf("accepted invalid result: %s", data)
		}
	}
}

func TestEmptyIdempotencyReservationFailsClosed(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	prompt := filepath.Join(t.TempDir(), "prompt.txt")
	if err := os.WriteFile(prompt, []byte("safe test prompt"), 0600); err != nil {
		t.Fatal(err)
	}
	const key = "isolated-reservation-test"
	hash := sha256.Sum256([]byte(key))
	keyPath := filepath.Join(root, "keys", hex.EncodeToString(hash[:])+".json")
	if err := os.MkdirAll(filepath.Dir(keyPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := captureStdout(t, func() error {
		return start([]string{"--state", root, "--dir", dir, "--prompt-file", prompt, "--key", key, "--format", "id"})
	})
	if err == nil || !strings.Contains(err.Error(), "reservation is unresolved") || got != "" {
		t.Fatalf("empty reservation should fail closed, output=%q err=%v", got, err)
	}
	contents, readErr := os.ReadFile(keyPath)
	if readErr != nil || len(contents) != 0 {
		t.Fatalf("unresolved reservation was changed: %q err=%v", contents, readErr)
	}
	entries, readErr := os.ReadDir(root)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 1 || entries[0].Name() != "keys" {
		t.Fatalf("unexpected job or runner state created: %v", entries)
	}
}

func TestWaitTimeoutDoesNotWriteOutcome(t *testing.T) {
	root := t.TempDir()
	id := "0123456789abcdef01234567"
	dir := filepath.Join(root, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "job.json"), []byte(`{"id":"`+id+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"id":"`+id+`","state":"pending"}`), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := captureStdout(t, func() error {
		return status([]string{"--state", root, "--id", id, "--format", "fields", "--timeout", "1ms"}, true)
	})
	if err == nil || got != "" {
		t.Fatalf("timed out wait emitted %q, err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "result.json")); !os.IsNotExist(err) {
		t.Fatal("wait timeout fabricated a result")
	}
}

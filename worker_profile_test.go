package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderWorkerUsesSharedProfileAndRequiredAddition(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "ai", "agents", "opencode", "worker.md")
	extra := filepath.Join(root, "ai-cli", "agents", "opencode", "worker-extra.md")
	for _, dir := range []string{filepath.Dir(base), filepath.Dir(extra)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	profile := "---\nsteps: 210\npermission:\n  task: deny\n---\nshared\n"
	if err := os.WriteFile(base, []byte(profile), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := renderWorker(root); err == nil || !strings.Contains(err.Error(), "worker addition") {
		t.Fatalf("missing addition must fail: %v", err)
	}
	if err := os.WriteFile(extra, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := renderWorker(root); err != nil {
		t.Fatalf("an empty addition must be accepted: %v", err)
	}
	if err := os.WriteFile(extra, []byte("cli detail\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := renderWorker(root)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != profile+"\n\ncli detail\n" {
		t.Fatalf("unexpected rendered profile: %q", got)
	}
	updated := strings.Replace(profile, "shared", "updated", 1)
	if err := os.WriteFile(base, []byte(updated), 0600); err != nil {
		t.Fatal(err)
	}
	got, err = renderWorker(root)
	if err != nil || !strings.Contains(string(got), "updated") {
		t.Fatalf("updated profile not used: %v", err)
	}
	if err := os.Remove(base); err != nil {
		t.Fatal(err)
	}
	if _, err := renderWorker(root); err == nil || !strings.Contains(err.Error(), "shared worker") {
		t.Fatalf("missing shared profile must fail: %v", err)
	}
}

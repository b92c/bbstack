package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/compiler"
	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/storage"
)

func setupCLITestHome(t *testing.T, profileName string, repoDir string, encrypted bool) (config.Paths, *profile.Resolver, repo.Identity) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("BBSTACK_HOME", home)
	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	g := config.GlobalConfig{
		Version:         1,
		UnmatchedPolicy: "quarantine",
		Profiles:        []string{profileName},
	}
	if err := config.SaveGlobal(paths, g); err != nil {
		t.Fatal(err)
	}
	pCfg := config.DefaultProfileConfig(profileName)
	pCfg.Match.Paths = []string{repoDir + "/**"}
	pCfg.Context.Embeddings = "disabled"
	if encrypted {
		pCfg.Encryption = config.EncryptionConfig{Enabled: true, KeyRef: "env:BBSTACK_TEST_CLI_KEY"}
	}
	if err := config.SaveProfile(paths, pCfg); err != nil {
		t.Fatal(err)
	}
	res, err := profile.NewResolver(paths, g)
	if err != nil {
		t.Fatal(err)
	}
	id, err := repo.ResolveIdentity(context.Background(), repoDir)
	if err != nil {
		t.Fatal(err)
	}
	return paths, res, id
}

func TestExplainAndExportPrompt_IncludesMemoriesAndSkipsQuarantined(t *testing.T) {
	ctx := context.Background()
	repoDir := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_, res, id := setupCLITestHome(t, "personal", repoDir, false)

	// 1. Before any DB exists, explain must succeed and must NOT create memory.db on disk
	h, err := res.Resolve("", id)
	if err != nil {
		t.Fatal(err)
	}
	if h.IsQuarantined() {
		t.Fatalf("expected repoDir to match personal profile, got quarantined (%s)", h.Reason())
	}
	var noDBBuf bytes.Buffer
	noDBCmd := newExplainCmd()
	noDBCmd.SetOut(&noDBBuf)
	noDBCmd.SetArgs([]string{"--repo", repoDir, "--json"})
	if err := noDBCmd.Execute(); err != nil {
		t.Fatalf("explain without DB failed: %v", err)
	}
	if _, statErr := os.Stat(h.DBPath()); !os.IsNotExist(statErr) {
		t.Fatalf("explain must not create empty memory.db on disk (statErr=%v)", statErr)
	}

	// 2. Seed a pinned learning and verify explain (--json and text) + export-prompt include it
	st, err := storage.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := st.SaveLearning(ctx, storage.Learning{
		Scope:      "repo",
		RepoID:     id.RepoID,
		Kind:       "rule",
		Title:      "Use BEGIN IMMEDIATE for WAL writes",
		Content:    "Always acquire write lock upfront in SQLite WAL mode.",
		Tags:       []string{"sqlite", "wal"},
		Status:     "verified",
		Pinned:     true,
		Score:      85,
		Confidence: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	// explain --json
	var jsonBuf bytes.Buffer
	explainJSONCmd := newExplainCmd()
	explainJSONCmd.SetOut(&jsonBuf)
	explainJSONCmd.SetArgs([]string{"--repo", repoDir, "--task", "sqlite wal", "--json"})
	if err := explainJSONCmd.Execute(); err != nil {
		t.Fatalf("explain --json failed: %v", err)
	}
	var compileRes compiler.CompileResult
	if err := json.Unmarshal(jsonBuf.Bytes(), &compileRes); err != nil {
		t.Fatalf("unmarshal explain --json: %v\nraw=%s", err, jsonBuf.String())
	}
	foundTrace := false
	for _, it := range compileRes.IncludedItems {
		if it.Layer == "memory" && it.ID == saved.LearningID && it.Reason == "ranked_memory" {
			foundTrace = true
			break
		}
	}
	if !foundTrace {
		t.Fatalf("expected memory trace item for %s (layer=memory, reason=ranked_memory), got %+v", saved.LearningID, compileRes.IncludedItems)
	}
	if !strings.Contains(compileRes.Markdown, "## Relevant Engineering Memories") || !strings.Contains(compileRes.Markdown, saved.Title) {
		t.Fatalf("expected Relevant Engineering Memories section in markdown, got:\n%s", compileRes.Markdown)
	}

	// plain explain
	var textBuf bytes.Buffer
	explainTextCmd := newExplainCmd()
	explainTextCmd.SetOut(&textBuf)
	explainTextCmd.SetArgs([]string{"--repo", repoDir})
	if err := explainTextCmd.Execute(); err != nil {
		t.Fatalf("explain text failed: %v", err)
	}
	if !strings.Contains(textBuf.String(), saved.LearningID) || !strings.Contains(textBuf.String(), "ranked_memory") {
		t.Fatalf("expected %s and ranked_memory in plain explain output:\n%s", saved.LearningID, textBuf.String())
	}

	// export-prompt
	var exportBuf bytes.Buffer
	exportCmd := newExportPromptCmd()
	exportCmd.SetOut(&exportBuf)
	exportCmd.SetArgs([]string{"--repo", repoDir, "--task", "sqlite wal"})
	if err := exportCmd.Execute(); err != nil {
		t.Fatalf("export-prompt failed: %v", err)
	}
	if !strings.Contains(exportBuf.String(), "## Relevant Engineering Memories") || !strings.Contains(exportBuf.String(), saved.Title) {
		t.Fatalf("expected Relevant Engineering Memories in export-prompt output:\n%s", exportBuf.String())
	}

	// 3. Quarantined profile must skip memory loading cleanly without error
	quarantinedDir := t.TempDir()
	var qBuf bytes.Buffer
	qCmd := newExplainCmd()
	qCmd.SetOut(&qBuf)
	qCmd.SetArgs([]string{"--repo", quarantinedDir, "--json"})
	if err := qCmd.Execute(); err != nil {
		t.Fatalf("explain for quarantined dir failed: %v", err)
	}
	var qRes compiler.CompileResult
	if err := json.Unmarshal(qBuf.Bytes(), &qRes); err != nil {
		t.Fatalf("unmarshal quarantined explain --json: %v", err)
	}
	if !qRes.Quarantined {
		t.Fatal("expected Quarantined=true")
	}
	for _, it := range qRes.IncludedItems {
		if it.Layer == "memory" {
			t.Fatalf("quarantined profile must not include memory items, got %+v", it)
		}
	}
}

func TestExplain_ExistingEncryptedDBMissingKeyReturnsError(t *testing.T) {
	repoDir := filepath.Join(t.TempDir(), "enc-app")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_, res, id := setupCLITestHome(t, "work", repoDir, true)

	t.Setenv("BBSTACK_TEST_CLI_KEY", "test-secret-key-123")
	h, err := res.Resolve("", id)
	if err != nil {
		t.Fatal(err)
	}
	st, err := storage.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	// Unset encryption key: DB exists on disk, so explain must return an error cleanly
	t.Setenv("BBSTACK_TEST_CLI_KEY", "")
	cmd := newExplainCmd()
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"--repo", repoDir})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected explain to return error when existing encrypted DB cannot be opened")
	}
}

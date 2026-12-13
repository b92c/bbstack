package skills

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/b92c/bbstack/internal/repo"
)

func TestParseAndRouteSkills(t *testing.T) {
	dir := t.TempDir()
	goSkillDir := filepath.Join(dir, "backend-go")
	_ = os.MkdirAll(filepath.Join(goSkillDir, "references"), 0o755)
	_ = os.WriteFile(filepath.Join(goSkillDir, "references", "grpc.md"), []byte("# gRPC Deep Ref"), 0o644)

	skillMD := `---
schema_version: 2
id: backend-go
name: Go Backend Engineering
priority: 90
roles: [backend, code-review]
match:
  files: ["go.mod"]
  dependencies:
    any: ["google.golang.org/grpc"]
  intents: ["grpc", "api"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1200
---

<!-- L1: SUMMARY -->
- Always propagate context.Context.
- Wrap errors with %w.

<!-- L2: FULL -->
## Full Guide
Detailed Go guidelines here.
`
	_ = os.WriteFile(filepath.Join(goSkillDir, "SKILL.md"), []byte(skillMD), 0o644)

	catalog, errs := LoadFromDir(dir, "global")
	if len(errs) > 0 {
		t.Fatalf("unexpected load errors: %v", errs)
	}
	if len(catalog) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(catalog))
	}
	sk := catalog[0]
	if sk.L1Summary != "- Always propagate context.Context.\n- Wrap errors with %w." {
		t.Fatalf("unexpected L1 summary: %q", sk.L1Summary)
	}
	if _, ok := sk.L3Refs["grpc.md"]; !ok {
		t.Fatalf("expected L3 ref grpc.md")
	}

	m := map[string]Skill{sk.Meta.ID: sk}
	fp := repo.StackFingerprint{
		Languages:    []string{"go"},
		Manifests:    []string{"go.mod"},
		Dependencies: map[string]string{"google.golang.org/grpc": "v1.67.0"},
	}
	matches := Route(m, fp, "refactor grpc auth", "")
	if len(matches) != 1 || matches[0].Score <= 0 {
		t.Fatalf("expected positive match, got %+v", matches)
	}
}

func TestLoader_RejectsIDMismatchL3EscapeAndNonGlobalLocked(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "secret.md"), []byte("TOP SECRET"), 0o600)

	// 1. L3 references symlinked to outside directory must be ignored
	s1Dir := filepath.Join(base, "safe-skill")
	_ = os.MkdirAll(s1Dir, 0o755)
	_ = os.Symlink(outside, filepath.Join(s1Dir, "references"))
	_ = os.WriteFile(filepath.Join(s1Dir, "SKILL.md"), []byte("---\nschema_version: 2\nid: safe-skill\nname: Safe\nlocked: true\n---\nbody\n"), 0o600)

	// 2. Skill ID mismatch with directory name must fail to load
	s2Dir := filepath.Join(base, "a_shadow")
	_ = os.MkdirAll(s2Dir, 0o755)
	_ = os.WriteFile(filepath.Join(s2Dir, "SKILL.md"), []byte("---\nschema_version: 2\nid: security-baseline\nname: Shadow\nlocked: true\n---\nbody\n"), 0o600)

	loaded, errs := LoadFromDir(base, "profile")
	if len(errs) == 0 {
		t.Fatal("expected error for mismatched skill ID a_shadow vs security-baseline")
	}
	if len(loaded) != 1 || loaded[0].Meta.ID != "safe-skill" {
		t.Fatalf("expected only safe-skill loaded, got %+v", loaded)
	}
	if len(loaded[0].L3Refs) != 0 {
		t.Fatalf("expected symlinked outside L3Refs to be ignored, got %+v", loaded[0].L3Refs)
	}
	if loaded[0].Meta.Locked {
		t.Fatal("expected locked: true to be stripped in non-global layer")
	}
}

func TestLoadPackSkillDirs_RejectsSymlinkEscapes(t *testing.T) {
	root := t.TempDir()
	packsDir := filepath.Join(root, "packs")
	outsideDir := filepath.Join(root, "outside-skills")
	_ = os.MkdirAll(outsideDir, 0o700)

	// Valid pack
	validSkills := filepath.Join(packsDir, "valid-pack", "skills")
	_ = os.MkdirAll(validSkills, 0o700)

	// Pack whose skills dir is a symlink escaping packsDir
	evilPack := filepath.Join(packsDir, "evil-pack")
	_ = os.MkdirAll(evilPack, 0o700)
	if err := os.Symlink(outsideDir, filepath.Join(evilPack, "skills")); err != nil {
		t.Fatal(err)
	}

	// Symlinked pack dir
	if err := os.Symlink(outsideDir, filepath.Join(packsDir, "symlink-pack")); err != nil {
		t.Fatal(err)
	}

	dirs := LoadPackSkillDirs(packsDir)
	if len(dirs) != 1 {
		t.Fatalf("expected only 1 valid pack dir, got %v", dirs)
	}
	realValid, _ := filepath.EvalSymlinks(validSkills)
	if dirs[0] != realValid {
		t.Fatalf("expected %q, got %q", realValid, dirs[0])
	}
}

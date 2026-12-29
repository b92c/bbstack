package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/b92c/bbstack/internal/skills"
)

func setupIsolatedXDG(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(base, "data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	return base
}

func runCLICmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := newRootCmd(AppHooks{})
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs(args)
	err := root.Execute()
	return buf.String(), err
}

func TestSkillsCatalogCLI_Lifecycle(t *testing.T) {
	base := setupIsolatedXDG(t)
	personalDir := filepath.Join(base, "repos")
	_ = os.MkdirAll(personalDir, 0o755)

	out, err := runCLICmd(t, "init", "--yes", "--personal-path", personalDir+"/**")
	if err != nil {
		t.Fatalf("init failed: %v\nout: %s", err, out)
	}
	if !strings.Contains(out, "Skills: 5 active / 21 in catalog") {
		t.Fatalf("unexpected init skills summary: %s", out)
	}

	// Catalog JSON shows 21 entries
	catOut, err := runCLICmd(t, "skills", "catalog", "--json")
	if err != nil {
		t.Fatalf("skills catalog --json failed: %v", err)
	}
	var entries []skills.CatalogEntry
	if err := json.Unmarshal([]byte(catOut), &entries); err != nil {
		t.Fatalf("invalid catalog json: %v\n%s", err, catOut)
	}
	if len(entries) != 21 {
		t.Fatalf("expected 21 catalog entries, got %d", len(entries))
	}

	// Enable optional role + infra skills globally
	if _, err := runCLICmd(t, "skills", "enable", "bug-fixer", "sql-postgres"); err != nil {
		t.Fatalf("skills enable failed: %v", err)
	}
	// Disable default stack skill for work profile only
	if _, err := runCLICmd(t, "skills", "disable", "frontend-react", "--profile", "work"); err != nil {
		t.Fatalf("skills disable --profile work failed: %v", err)
	}
	// Disabling locked security-baseline must fail
	if _, err := runCLICmd(t, "skills", "disable", "security-baseline"); err == nil {
		t.Fatal("expected disabling locked security-baseline to fail")
	}

	// Verify personal still has frontend-react while work does not
	pList, err := runCLICmd(t, "skills", "list", "--profile", "personal")
	if err != nil {
		t.Fatalf("skills list personal failed: %v", err)
	}
	if !strings.Contains(pList, "frontend-react") || !strings.Contains(pList, "bug-fixer") || !strings.Contains(pList, "sql-postgres") {
		t.Fatalf("unexpected personal skills list:\n%s", pList)
	}
	wList, err := runCLICmd(t, "skills", "list", "--profile", "work")
	if err != nil {
		t.Fatalf("skills list work failed: %v", err)
	}
	if strings.Contains(wList, "frontend-react") {
		t.Fatalf("expected frontend-react disabled in work profile:\n%s", wList)
	}

	// Show command prints L1/L2
	showOut, err := runCLICmd(t, "skills", "show", "backend-go")
	if err != nil {
		t.Fatalf("skills show failed: %v", err)
	}
	if !strings.Contains(showOut, "Go Backend Engineering") || !strings.Contains(showOut, "L1 Summary") {
		t.Fatalf("unexpected skills show output:\n%s", showOut)
	}

	// Customize ejects built-in skill to disk with 0600 perms
	custOut, err := runCLICmd(t, "skills", "customize", "bug-fixer")
	if err != nil {
		t.Fatalf("skills customize failed: %v\nout: %s", err, custOut)
	}
	target := filepath.Join(base, "config", "bbstack", "skills", "bug-fixer", "SKILL.md")
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("expected customized SKILL.md at %s: %v", target, err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perms on customized SKILL.md, got %o", info.Mode().Perm())
	}

	// Lint passes on all 21 catalog skills
	lintOut, err := runCLICmd(t, "skills", "lint")
	if err != nil {
		t.Fatalf("skills lint failed: %v\nout: %s", err, lintOut)
	}
	if !strings.Contains(lintOut, "0 warning(s)") {
		t.Fatalf("expected 0 warnings from lint, got: %s", lintOut)
	}
}

func TestInit_SkillsFlags(t *testing.T) {
	t.Run("no-presets keeps only locked", func(t *testing.T) {
		setupIsolatedXDG(t)
		out, err := runCLICmd(t, "init", "--yes", "--no-presets")
		if err != nil {
			t.Fatalf("init --no-presets failed: %v\nout: %s", err, out)
		}
		if !strings.Contains(out, "Skills: 1 active / 21 in catalog") {
			t.Fatalf("expected 1 active skill with --no-presets, got:\n%s", out)
		}
	})

	t.Run("explicit skills csv", func(t *testing.T) {
		setupIsolatedXDG(t)
		out, err := runCLICmd(t, "init", "--yes", "--skills", "frontend-react,backend-go")
		if err != nil {
			t.Fatalf("init --skills failed: %v\nout: %s", err, out)
		}
		// 2 requested + 1 locked security-baseline = 3
		if !strings.Contains(out, "Skills: 3 active / 21 in catalog") {
			t.Fatalf("expected 3 active skills with --skills, got:\n%s", out)
		}
	})
}

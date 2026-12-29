package skills

import (
	"slices"
	"testing"

	"github.com/b92c/bbstack/internal/repo"
)

func TestBuiltinCatalog_AllValidZeroWarnings(t *testing.T) {
	builtins, errs := LoadBuiltin()
	if len(errs) > 0 {
		t.Fatalf("expected 0 builtin load errors, got %v", errs)
	}
	if len(builtins) != 21 {
		t.Fatalf("expected 21 built-in skills, got %d", len(builtins))
	}
	m := make(map[string]Skill, len(builtins))
	for _, sk := range builtins {
		if sk.Layer != "builtin" {
			t.Fatalf("expected layer=builtin for %s, got %s", sk.Meta.ID, sk.Layer)
		}
		m[sk.Meta.ID] = sk
	}
	if warnings := ValidateCatalog(m); len(warnings) > 0 {
		t.Fatalf("expected 0 catalog warnings, got %v", warnings)
	}
}

func TestBuiltinCatalog_DefaultActiveExactFive(t *testing.T) {
	want := []string{"security-baseline", "code-review", "frontend-react", "backend-go", "backend-python"}
	got := DefaultActiveIDs()
	if !slices.Equal(got, want) {
		t.Fatalf("DefaultActiveIDs() = %v, want %v", got, want)
	}

	active, entries, errs := LoadEffective(LoadOptions{
		IncludeBuiltin:  true,
		CatalogDefaults: true,
	})
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(entries) != 21 {
		t.Fatalf("expected 21 catalog entries, got %d", len(entries))
	}
	if len(active) != 5 {
		t.Fatalf("expected 5 default-active skills, got %d (%v)", len(active), active)
	}
	for _, id := range want {
		if _, ok := active[id]; !ok {
			t.Fatalf("expected default-active skill %q to be active", id)
		}
	}
}

func TestBuiltinCatalog_StackRoutingIsolation(t *testing.T) {
	active, _, errs := LoadEffective(LoadOptions{
		IncludeBuiltin:  true,
		CatalogDefaults: true,
	})
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}

	cases := []struct {
		name    string
		fp      repo.StackFingerprint
		wantID  string
		notWant []string
	}{
		{
			name: "react repo",
			fp: repo.StackFingerprint{
				Languages:    []string{"typescript"},
				Manifests:    []string{"package.json"},
				Dependencies: map[string]string{"react": "19.0.0"},
			},
			wantID:  "frontend-react",
			notWant: []string{"backend-go", "backend-python"},
		},
		{
			name: "go repo",
			fp: repo.StackFingerprint{
				Languages: []string{"go"},
				Manifests: []string{"go.mod"},
			},
			wantID:  "backend-go",
			notWant: []string{"frontend-react", "backend-python"},
		},
		{
			name: "python repo",
			fp: repo.StackFingerprint{
				Languages: []string{"python"},
				Manifests: []string{"pyproject.toml"},
			},
			wantID:  "backend-python",
			notWant: []string{"frontend-react", "backend-go"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			matches := Route(active, tc.fp, "", "")
			got := make(map[string]bool, len(matches))
			for _, m := range matches {
				got[m.Skill.Meta.ID] = true
			}
			if !got[tc.wantID] {
				t.Fatalf("expected %q to match %s, got %+v", tc.wantID, tc.name, matches)
			}
			for _, nw := range tc.notWant {
				if got[nw] {
					t.Fatalf("did not expect %q to match %s", nw, tc.name)
				}
			}
		})
	}
}

func TestLoadEffective_PrecedenceAndLockedGuard(t *testing.T) {
	active, _, errs := LoadEffective(LoadOptions{
		IncludeBuiltin:  true,
		CatalogDefaults: true,
		GlobalEnabled:   []string{"bug-fixer", "sql-postgres"},
		GlobalDisabled:  []string{"backend-python", "security-baseline"},
		ProfileEnable:   []string{"security-auditor"},
		ProfileDisable:  []string{"frontend-react", "security-baseline"},
	})
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	mustActive := []string{"security-baseline", "code-review", "backend-go", "bug-fixer", "sql-postgres", "security-auditor"}
	for _, id := range mustActive {
		if _, ok := active[id]; !ok {
			t.Fatalf("expected %q to be active", id)
		}
	}
	mustInactive := []string{"backend-python", "frontend-react", "prompt-engineer"}
	for _, id := range mustInactive {
		if _, ok := active[id]; ok {
			t.Fatalf("expected %q to be inactive", id)
		}
	}
}

package doctor

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/skills"
)

// HealthCheckItem represents a single diagnostic check line.
type HealthCheckItem struct {
	Status string // OK | WARN | FAIL
	Detail string
}

// ProfileHealthReport holds single-profile scoped diagnostic results.
type ProfileHealthReport struct {
	Items  []HealthCheckItem
	Issues int
}

// CheckProfileDirNotTracked checks whether a profile's config directory is tracked in ConfigDir's git remote.
// It passes a ConfigDir-relative path (safe for symlinked dotfiles repos), fails closed as WARN on git errors,
// and normalizes remote URLs so embedded credentials are stripped.
func CheckProfileDirNotTracked(ctx context.Context, paths config.Paths, profileName string) *HealthCheckItem {
	remote, err := repo.RunGit(ctx, paths.ConfigDir, "remote", "get-url", "origin")
	if err != nil || remote == "" {
		return nil
	}
	relProfDir := filepath.Join("profiles", filepath.Base(profileName))
	out, err := repo.RunGit(ctx, paths.ConfigDir, "ls-files", "--", relProfDir)
	if err != nil {
		return &HealthCheckItem{
			Status: "WARN",
			Detail: fmt.Sprintf("unable to verify git tracking for %s: %v", relProfDir, err),
		}
	}
	if out != "" {
		return &HealthCheckItem{
			Status: "FAIL",
			Detail: fmt.Sprintf("%s is tracked in git repo (%s)!", relProfDir, repo.NormalizeRemote(remote)),
		}
	}
	return &HealthCheckItem{
		Status: "OK",
		Detail: fmt.Sprintf("%s is not tracked in config git repo", relProfDir),
	}
}

// RunProfileHealthChecks performs doctor checks strictly scoped to activeProfileName without inspecting other profiles.
// Callers that already loaded the skill catalog may pass cat and loadErrs to avoid parsing skills twice.
func RunProfileHealthChecks(ctx context.Context, paths config.Paths, activeProfileName string, cat map[string]skills.Skill, loadErrs []error) ProfileHealthReport {
	var rep ProfileHealthReport

	global, err := config.LoadGlobal(paths)
	if err != nil {
		rep.Items = append(rep.Items, HealthCheckItem{
			Status: "FAIL",
			Detail: fmt.Sprintf("Global config: %v", err),
		})
		rep.Issues++
	} else {
		rep.Items = append(rep.Items, HealthCheckItem{
			Status: "OK",
			Detail: fmt.Sprintf("Global config (unmatched_policy=%s)", global.UnmatchedPolicy),
		})
	}

	profileSkillsDir := ""
	if activeProfileName == "" || activeProfileName == "quarantine" {
		rep.Items = append(rep.Items, HealthCheckItem{
			Status: "WARN",
			Detail: "Profile \"quarantine\": isolated read-only mode (profile config/storage skipped)",
		})
	} else {
		if _, err := config.LoadProfile(paths, activeProfileName); err != nil {
			rep.Items = append(rep.Items, HealthCheckItem{
				Status: "FAIL",
				Detail: fmt.Sprintf("Profile %q: %v", activeProfileName, err),
			})
			rep.Issues++
		} else {
			rep.Items = append(rep.Items, HealthCheckItem{
				Status: "OK",
				Detail: fmt.Sprintf("Profile %q validated (zero literal secrets)", activeProfileName),
			})
		}

		if gitItem := CheckProfileDirNotTracked(ctx, paths, activeProfileName); gitItem != nil {
			rep.Items = append(rep.Items, *gitItem)
			if gitItem.Status == "FAIL" {
				rep.Issues++
			}
		}
		profileSkillsDir = paths.ProfileSkillsDir(activeProfileName)
	}

	if cat == nil && loadErrs == nil {
		cat, loadErrs = skills.LoadLayered(paths.SkillsDir(), skills.LoadPackSkillDirs(paths.PacksDir()), profileSkillsDir)
	}
	for _, le := range loadErrs {
		rep.Items = append(rep.Items, HealthCheckItem{
			Status: "WARN",
			Detail: fmt.Sprintf("Skill load error: %v", le),
		})
		rep.Issues++
	}
	for _, w := range skills.ValidateCatalog(cat) {
		rep.Items = append(rep.Items, HealthCheckItem{
			Status: "WARN",
			Detail: w,
		})
	}
	rep.Items = append(rep.Items, HealthCheckItem{
		Status: "OK",
		Detail: fmt.Sprintf("Loaded %d skills (global + packs + active profile)", len(cat)),
	})

	return rep
}

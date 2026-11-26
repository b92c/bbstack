package dream

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"github.com/b92c/bbstack/internal/repo"
)

type GroundTruthSignal struct {
	Outcome string  // verified_pass | user_reverted | unknown
	Type    string  // git_retained | git_reverted | user_manual_rewrite
	Weight  float64 // +8 or -20
	Note    string
}

// CorrelateGitGroundTruth checks if files changed in a session were subsequently reverted or rewritten.
func CorrelateGitGroundTruth(ctx context.Context, repoPath, headBefore, headAfter, filesChangedJSON string) GroundTruthSignal {
	if repoPath == "" {
		return GroundTruthSignal{Outcome: "unknown"}
	}
	if _, err := os.Stat(repoPath); err != nil {
		return GroundTruthSignal{Outcome: "unknown", Note: "repo path unavailable"}
	}

	var files []string
	_ = json.Unmarshal([]byte(filesChangedJSON), &files)

	// 1. Check recent commit messages for explicit git revert touching session files
	if headAfter != "" {
		logOut, err := repo.RunGit(ctx, repoPath, "log", "-n", "15", "--oneline", headAfter+"..HEAD")
		if err == nil && logOut != "" {
			for _, line := range strings.Split(logOut, "\n") {
				lower := strings.ToLower(line)
				if strings.Contains(lower, "revert") {
					return GroundTruthSignal{
						Outcome: "user_reverted",
						Type:    "git_reverted",
						Weight:  -20.0,
						Note:    "detected subsequent revert commit: " + line,
					}
				}
			}
		}
	}

	// 2. Check if headAfter != "" and files changed in the session were heavily overwritten after headAfter
	if headAfter != "" && headBefore != "" && headBefore != headAfter && len(files) > 0 {
		diffStat, err := repo.RunGit(ctx, repoPath, "diff", "--numstat", headAfter, "HEAD", "--", files[0])
		if err == nil && diffStat != "" {
			// If significant churn occurred immediately after session, flag manual rewrite
			fields := strings.Fields(diffStat)
			if len(fields) >= 2 && fields[0] != "0" && fields[1] != "0" {
				return GroundTruthSignal{
					Outcome: "user_reverted",
					Type:    "user_manual_rewrite",
					Weight:  -20.0,
					Note:    "post-session manual rewrite detected on " + files[0],
				}
			}
		}
		return GroundTruthSignal{
			Outcome: "verified_pass",
			Type:    "git_retained",
			Weight:  8.0,
			Note:    "session commit retained in HEAD",
		}
	}

	return GroundTruthSignal{Outcome: "unknown"}
}

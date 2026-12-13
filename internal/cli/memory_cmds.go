package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/dlp"
	"github.com/b92c/bbstack/internal/embeddings"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/b92c/bbstack/internal/repo"
	"github.com/b92c/bbstack/internal/retrieval"
	"github.com/b92c/bbstack/internal/storage"
	"github.com/spf13/cobra"
)

func RegisterPhase2Commands(root *cobra.Command) {
	root.AddCommand(
		newRememberCmd(),
		newForgetCmd(),
		newMemoryCmd(),
		newModelsCmd(),
		newAuditCmd(),
	)
}

func resolveHandleForCLI(ctx context.Context, repoPath, explicitProfile string) (*profile.Handle, repo.Identity, error) {
	return resolveHandleInternalForCLI(ctx, repoPath, explicitProfile, false)
}

func resolveAutoHandleForCLI(ctx context.Context, repoPath string) (*profile.Handle, repo.Identity, error) {
	return resolveHandleInternalForCLI(ctx, repoPath, "", true)
}

func resolveHandleInternalForCLI(ctx context.Context, repoPath, explicitProfile string, autoOnly bool) (*profile.Handle, repo.Identity, error) {
	if repoPath == "" || repoPath == "." {
		wd, err := os.Getwd()
		if err != nil {
			return nil, repo.Identity{}, err
		}
		repoPath = wd
	}
	paths, err := config.ResolvePaths()
	if err != nil {
		return nil, repo.Identity{}, err
	}
	global, err := config.LoadGlobal(paths)
	if err != nil {
		return nil, repo.Identity{}, err
	}
	res, err := profile.NewResolver(paths, global)
	if err != nil {
		return nil, repo.Identity{}, err
	}
	id, err := repo.ResolveIdentity(ctx, repoPath)
	if err != nil {
		return nil, repo.Identity{}, err
	}
	var h *profile.Handle
	if autoOnly {
		h, err = res.ResolveAuto(id)
	} else {
		h, err = res.Resolve(explicitProfile, id)
	}
	if err != nil {
		return nil, repo.Identity{}, err
	}
	return h, id, nil
}

func resolveStoreForCLI(ctx context.Context, repoPath, explicitProfile string) (*profile.Handle, repo.Identity, *storage.Store, error) {
	h, id, err := resolveHandleForCLI(ctx, repoPath, explicitProfile)
	if err != nil {
		return nil, repo.Identity{}, nil, err
	}
	st, err := storage.Open(h)
	if err != nil {
		return nil, repo.Identity{}, nil, err
	}
	return h, id, st, nil
}

func newRememberCmd() *cobra.Command {
	var repoPath, explicitProfile, kind, scope string
	var pin bool
	cmd := &cobra.Command{
		Use:   "remember <rule_or_decision>",
		Short: "Persist an explicit, human-verified engineering learning",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			h, id, st, err := resolveStoreForCLI(cmd.Context(), repoPath, explicitProfile)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()

			text := args[0]
			title := dlp.SanitizeTerminalLine(text)
			if runes := []rune(title); len(runes) > 96 {
				title = string(runes[:93]) + "..."
			}
			repoID := id.RepoID
			if scope == "profile" {
				repoID = ""
			}
			saved, err := st.SaveLearning(cmd.Context(), storage.Learning{
				Scope:      scope,
				RepoID:     repoID,
				Kind:       kind,
				Title:      title,
				Content:    text,
				Tags:       []string{kind, "human_explicit"},
				Status:     "verified",
				Pinned:     pin,
				Score:      75.0,
				Confidence: 0.85,
			})
			if err != nil {
				return err
			}
			_ = st.AddEvidence(cmd.Context(), saved.LearningID, "", "", "human_explicit", 25.0, "cli remember")
			fmt.Printf("Saved [%s] in profile=%s scope=%s pinned=%v\n", saved.LearningID, h.Name(), scope, pin)
			return nil
		},
	}
	cmd.Flags().StringVar(&repoPath, "repo", ".", "Repository path")
	cmd.Flags().StringVar(&explicitProfile, "profile", "", "Explicit profile")
	cmd.Flags().StringVar(&kind, "kind", "rule", "rule | decision | anti_pattern | pitfall | preference")
	cmd.Flags().StringVar(&scope, "scope", "repo", "repo | profile | stack")
	cmd.Flags().BoolVar(&pin, "pin", false, "Pin learning (exempt from temporal decay)")
	return cmd
}

func newForgetCmd() *cobra.Command {
	var repoPath, explicitProfile string
	cmd := &cobra.Command{
		Use:   "forget <learning_id>",
		Short: "Reject and remove a learning from active search indices",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, id, st, err := resolveStoreForCLI(cmd.Context(), repoPath, explicitProfile)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			if err := st.DeleteLearningForRepo(cmd.Context(), args[0], id.RepoID); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Forgotten %s\n", dlp.SanitizeTerminalLine(args[0]))
			return nil
		},
	}
	cmd.Flags().StringVar(&repoPath, "repo", ".", "Repository path")
	cmd.Flags().StringVar(&explicitProfile, "profile", "", "Explicit profile")
	return cmd
}

func newMemoryCmd() *cobra.Command {
	var repoPath, explicitProfile string
	cmd := &cobra.Command{
		Use:   "memory",
		Short: "Search and inspect persisted memories",
	}

	searchCmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search memories using hybrid FTS5 + local embeddings",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			h, id, st, err := resolveStoreForCLI(cmd.Context(), repoPath, explicitProfile)
			if err != nil {
				return err
			}
			_ = st.Close()
			eng := retrieval.NewEngine(embeddings.NewLazyLocalEmbedder(h.Config().Context.EmbeddingModel, h.Paths().ModelsCacheDir()))
			defer eng.Close()
			recs, err := eng.SearchMemory(cmd.Context(), h, id.RepoID, args[0], "", 10)
			if err != nil {
				return err
			}
			for _, r := range recs {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[%s] (%.0f | %s | %s) %s\n",
					dlp.SanitizeTerminalLine(r.LearningID), r.Score, dlp.SanitizeTerminalLine(r.Kind),
					dlp.SanitizeTerminalLine(r.Scope), dlp.SanitizeTerminalLine(r.Title))
			}
			return nil
		},
	}
	searchCmd.Flags().StringVar(&repoPath, "repo", ".", "Repository path")
	searchCmd.Flags().StringVar(&explicitProfile, "profile", "", "Explicit profile")

	inspectCmd := &cobra.Command{
		Use:   "inspect <learning_id>",
		Short: "Inspect a learning record in JSON",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, id, st, err := resolveStoreForCLI(cmd.Context(), repoPath, explicitProfile)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			l, err := st.GetLearning(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if l.Scope == "repo" && l.RepoID != id.RepoID {
				return fmt.Errorf("learning %q belongs to a different repository", args[0])
			}
			b, _ := json.MarshalIndent(l, "", "  ")
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(b))
			return nil
		},
	}
	inspectCmd.Flags().StringVar(&repoPath, "repo", ".", "Repository path")
	inspectCmd.Flags().StringVar(&explicitProfile, "profile", "", "Explicit profile")

	var listRepoPath, listProfile, kind, scope, status string
	var pinnedOnly, asJSON bool
	var limit int
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List persisted memories for the active profile and repository",
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 1 || limit > 500 {
				return fmt.Errorf("invalid --limit %d (must be between 1 and 500)", limit)
			}
			h, id, err := resolveHandleForCLI(cmd.Context(), listRepoPath, listProfile)
			if err != nil {
				return err
			}
			if h.IsQuarantined() {
				return fmt.Errorf("cannot list memories for quarantined profile %q (%s)", h.Name(), h.Reason())
			}
			out := cmd.OutOrStdout()
			linfo, statErr := os.Lstat(h.DBPath())
			if statErr != nil {
				if os.IsNotExist(statErr) {
					if asJSON {
						_, _ = fmt.Fprintln(out, "[]")
					}
					return nil
				}
				return statErr
			}
			if linfo.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("database path %q must not be a symlink", h.DBPath())
			}
			st, err := storage.Open(h)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()

			items, err := st.ListLearnings(cmd.Context(), storage.ListFilter{
				RepoID:     id.RepoID,
				Kind:       kind,
				Scope:      scope,
				PinnedOnly: pinnedOnly,
				Status:     status,
				Limit:      limit,
			})
			if err != nil {
				return err
			}
			if asJSON {
				if items == nil {
					items = []storage.Learning{}
				}
				b, err := json.MarshalIndent(items, "", "  ")
				if err != nil {
					return err
				}
				_, _ = fmt.Fprintln(out, string(b))
				return nil
			}
			for _, l := range items {
				_, _ = fmt.Fprintf(out, "[%s] (%.0f | %s | %s) %s\n",
					dlp.SanitizeTerminalLine(l.LearningID), l.Score, dlp.SanitizeTerminalLine(l.Kind),
					dlp.SanitizeTerminalLine(l.Scope), dlp.SanitizeTerminalLine(l.Title))
			}
			return nil
		},
	}
	listCmd.Flags().StringVar(&listRepoPath, "repo", ".", "Repository path")
	listCmd.Flags().StringVar(&listProfile, "profile", "", "Explicit profile")
	listCmd.Flags().StringVar(&kind, "kind", "", "Filter by kind: rule | decision | anti_pattern | pitfall | preference")
	listCmd.Flags().StringVar(&scope, "scope", "", "Filter by scope: repo | profile | stack")
	listCmd.Flags().BoolVar(&pinnedOnly, "pinned", false, "Only show pinned memories")
	listCmd.Flags().StringVar(&status, "status", "", "Filter by status (default active/verified/promotion_pending, or 'all')")
	listCmd.Flags().IntVar(&limit, "limit", 50, "Maximum memories to return (1-500)")
	listCmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")

	cmd.AddCommand(searchCmd, inspectCmd, listCmd)
	return cmd
}

func newModelsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "models",
		Short: "Manage lightweight local embedding models",
	}

	list := &cobra.Command{
		Use:   "list",
		Short: "List available and downloaded local embedding models",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := config.ResolvePaths()
			if err != nil {
				return err
			}
			for _, m := range embeddings.BuiltinCatalog {
				status := "not downloaded"
				if info, err := os.Stat(filepath.Join(paths.ModelsCacheDir(), m.ID+".bin")); err == nil {
					status = fmt.Sprintf("installed (%.1f MB)", float64(info.Size())/(1024*1024))
				}
				fmt.Printf("%-26s dims=%d ~%3dMB  [%s]\n  %s\n", m.ID, m.Dims, m.SizeMB, status, m.Description)
			}
			return nil
		},
	}

	var skipVerify bool
	pull := &cobra.Command{
		Use:   "pull <model_id>",
		Short: "Download a lightweight local embedding model with SHA-256 verification",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			spec, ok := embeddings.FindSpec(args[0])
			if !ok {
				return fmt.Errorf("unknown model %q (run 'bbstack models list')", args[0])
			}
			paths, err := config.ResolvePaths()
			if err != nil {
				return err
			}
			fmt.Printf("Downloading %s (~%d MB)...\n", spec.ID, spec.SizeMB)
			outPath, err := embeddings.PullModel(cmd.Context(), spec, paths.ModelsCacheDir(), spec.SHA256, skipVerify)
			if err != nil {
				return err
			}
			fmt.Printf("Installed %s at %s\n", spec.ID, outPath)
			return nil
		},
	}
	pull.Flags().BoolVar(&skipVerify, "skip-sha256", false, "Skip SHA-256 verification (for mirror testing)")

	remove := &cobra.Command{
		Use:   "remove <model_id>",
		Short: "Delete a downloaded local model",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := embeddings.ValidateModelID(args[0]); err != nil {
				return err
			}
			paths, err := config.ResolvePaths()
			if err != nil {
				return err
			}
			target := filepath.Join(paths.ModelsCacheDir(), args[0]+".bin")
			if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
				return err
			}
			fmt.Printf("Removed %s\n", args[0])
			return nil
		},
	}

	bench := &cobra.Command{
		Use:   "bench <model_id>",
		Short: "Benchmark local embedding latency",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := embeddings.ValidateModelID(args[0]); err != nil {
				return err
			}
			paths, err := config.ResolvePaths()
			if err != nil {
				return err
			}
			emb := embeddings.NewLazyLocalEmbedder(args[0], paths.ModelsCacheDir())
			t0 := time.Now()
			for i := 0; i < 100; i++ {
				if _, err := emb.Embed(cmd.Context(), "Avoid N+1 queries using gorm.Preload in repository layer"); err != nil {
					return err
				}
			}
			avg := float64(time.Since(t0).Microseconds()) / 100.0 / 1000.0
			fmt.Printf("Model %s: avg %.3f ms/query over 100 iterations\n", args[0], avg)
			return nil
		},
	}

	cmd.AddCommand(list, pull, remove, bench)
	return cmd
}

func newAuditCmd() *cobra.Command {
	var profileFilter string
	cmd := &cobra.Command{
		Use:   "audit",
		Short: "Display recent DLP redaction and policy audit events",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := config.ResolvePaths()
			if err != nil {
				return err
			}
			var targets []string
			if profileFilter != "" {
				targets = []string{paths.ProfileAuditLogPath(profileFilter)}
			} else {
				if matches, err := filepath.Glob(filepath.Join(paths.StateDir, "audit-*.log")); err == nil {
					targets = append(targets, matches...)
				}
				targets = append(targets, paths.AuditLogPath())
			}

			printed := false
			for _, logPath := range targets {
				lines, err := dlp.ReadBoundedTailLines(logPath, 50, 1<<20)
				if err != nil {
					if os.IsNotExist(err) {
						continue
					}
					return err
				}
				for _, l := range lines {
					cleanLine := dlp.SanitizeTerminalLine(l)
					if cleanLine != "" {
						_, _ = fmt.Fprintln(cmd.OutOrStdout(), cleanLine)
						printed = true
					}
				}
			}
			if !printed {
				fmt.Println("No audit events recorded.")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&profileFilter, "profile", "", "Optional profile name to filter audit logs")
	return cmd
}

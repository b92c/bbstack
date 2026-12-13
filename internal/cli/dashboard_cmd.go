package cli

import (
	"github.com/b92c/bbstack/internal/tui"
	"github.com/spf13/cobra"
)

func newDashboardCmd() *cobra.Command {
	var repoPath, explicitProfile string
	cmd := &cobra.Command{
		Use:     "dashboard",
		Aliases: []string{"tui"},
		Short:   "Launch the interactive bbstack terminal dashboard",
		RunE: func(cmd *cobra.Command, args []string) error {
			h, id, err := resolveHandleForCLI(cmd.Context(), repoPath, explicitProfile)
			if err != nil {
				return err
			}
			targetPath := repoPath
			if targetPath == "" || targetPath == "." {
				targetPath = id.RootPath
			}
			return tui.RunDashboardTUI(cmd.Context(), h, id, targetPath)
		},
	}
	cmd.Flags().StringVar(&repoPath, "repo", ".", "Repository path")
	cmd.Flags().StringVar(&explicitProfile, "profile", "", "Explicit profile override")
	return cmd
}

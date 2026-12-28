package cli

import (
	"fmt"
	"log"
	"os"

	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/mcpserver"
	"github.com/b92c/bbstack/internal/profile"
	"github.com/spf13/cobra"
)

var (
	Version = "0.1.0-dev"
	Commit  = "dev"
)

// AppHooks allows Phase 2/3 packages to attach optional memory, dream, models, and eval commands
// without coupling Phase 1 core to heavy dependencies.
type AppHooks struct {
	MemoryFactory func(paths config.Paths) mcpserver.MemoryBackend
	ExtraCommands func(root *cobra.Command)
}

func Execute(hooks AppHooks) error {
	return newRootCmd(hooks).Execute()
}

func newRootCmd(hooks AppHooks) *cobra.Command {
	root := &cobra.Command{
		Use:          "bbstack",
		Short:        "Local-First Context & Memory Control Plane for AI Agents",
		Version:      Version,
		SilenceUsage: true,
	}
	root.SetVersionTemplate(fmt.Sprintf("bbstack {{.Version}} (commit=%s, cgo=false)\n", Commit))

	root.AddCommand(
		newVersionCmd(),
		newInitCmd(),
		newSetupCmd(),
		newDoctorCmd(),
		newExplainCmd(),
		newSkillsCmd(),
		newOverrideCmd(),
		newExportPromptCmd(),
		newMCPCmd(hooks),
	)

	if hooks.ExtraCommands != nil {
		hooks.ExtraCommands(root)
	}

	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()

	defaultHelp := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if cmd == root {
			_, _ = fmt.Fprint(cmd.OutOrStdout(), renderRootHelp(root, cmd.OutOrStdout(), shouldUseColor(cmd.OutOrStdout())))
			return
		}
		defaultHelp(cmd, args)
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "\nDocs: %s\n", repoGitHubURL)
	})

	return root
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print bbstack version and build metadata",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Printf("bbstack %s (commit=%s, cgo=false)\n", Version, Commit)
		},
	}
}

func newMCPCmd(hooks AppHooks) *cobra.Command {
	var lockedProfile string
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "MCP server commands",
	}
	serve := &cobra.Command{
		Use:   "serve",
		Short: "Run the bbstack MCP server over stdio",
		RunE: func(cmd *cobra.Command, args []string) error {
			// Guardrail 3: Never write logs to stdout on stdio MCP transport.
			log.SetOutput(os.Stderr)

			paths, err := config.ResolvePaths()
			if err != nil {
				return err
			}
			global, err := config.LoadGlobal(paths)
			if err != nil {
				return fmt.Errorf("bbstack is not initialized (run 'bbstack init'): %w", err)
			}
			res, err := profile.NewResolver(paths, global)
			if err != nil {
				return err
			}
			var mem mcpserver.MemoryBackend
			if hooks.MemoryFactory != nil {
				mem = hooks.MemoryFactory(paths)
			}
			srv := mcpserver.New(mcpserver.Options{
				Paths:         paths,
				Resolver:      res,
				LockedProfile: lockedProfile,
				Memory:        mem,
				Version:       Version,
			})
			return srv.RunStdio(cmd.Context())
		},
	}
	serve.Flags().StringVar(&lockedProfile, "profile", "", "Lock this MCP server session to a single profile")
	cmd.AddCommand(serve)
	return cmd
}

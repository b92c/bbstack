package cli

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-isatty"
	"github.com/muesli/termenv"
	"github.com/spf13/cobra"
)

const (
	repoGitHubURL = "https://github.com/b92c/bbstack"
	repoIssuesURL = "https://github.com/b92c/bbstack/issues"
	repoGuideURL  = "https://github.com/b92c/bbstack/blob/main/docs/tutorial-dia-a-dia.md"
)

var bbstackLogoLines = []string{
	" ██████╗ ██████╗ ███████╗████████╗ █████╗  ██████╗██╗  ██╗",
	" ██╔══██╗██╔══██╗██╔════╝╚══██╔══╝██╔══██╗██╔════╝██║ ██╔╝",
	" ██████╔╝██████╔╝███████╗   ██║   ███████║██║     █████╔╝ ",
	" ██╔══██╗██╔══██╗╚════██║   ██║   ██╔══██║██║     ██╔═██╗ ",
	" ██████╔╝██████╔╝███████║   ██║   ██║  ██║╚██████╗██║  ██╗",
	" ╚═════╝ ╚═════╝ ╚══════╝   ╚═╝   ╚═╝  ╚═╝ ╚═════╝╚═╝  ╚═╝",
}

var logoGradient = []string{
	"#38BDF8",
	"#60A5FA",
	"#818CF8",
	"#A78BFA",
	"#C084FC",
	"#94A3B8",
}

type commandGroup struct {
	title string
	names []string
}

var rootCommandGroups = []commandGroup{
	{
		title: "Getting Started & Control Plane",
		names: []string{"init", "setup", "doctor", "dashboard"},
	},
	{
		title: "Context & Skills",
		names: []string{"explain", "export-prompt", "skills", "override"},
	},
	{
		title: "Memory & Dream System",
		names: []string{"remember", "forget", "memory", "dream", "models"},
	},
	{
		title: "Integrations, Audit & Utilities",
		names: []string{"mcp", "audit", "eval", "version", "help", "completion"},
	},
}

func shouldUseColor(out io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" || strings.EqualFold(os.Getenv("TERM"), "dumb") {
		return false
	}
	if force := os.Getenv("CLICOLOR_FORCE"); force != "" && force != "0" {
		return true
	}
	if f, ok := out.(*os.File); ok {
		fd := f.Fd()
		return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
	}
	return false
}

func renderRootHelp(root *cobra.Command, out io.Writer, color bool) string {
	r := lipgloss.NewRenderer(out)
	if color {
		r.SetColorProfile(termenv.TrueColor)
	} else {
		r.SetColorProfile(termenv.Ascii)
	}

	sectionStyle := r.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8"))
	groupStyle := r.NewStyle().Bold(true).Foreground(lipgloss.Color("#A78BFA"))
	cmdStyle := r.NewStyle().Bold(true).Foreground(lipgloss.Color("#E2E8F0"))
	taglineStyle := r.NewStyle().Foreground(lipgloss.Color("#CBD5E1"))
	dimStyle := r.NewStyle().Foreground(lipgloss.Color("#64748B"))
	linkStyle := r.NewStyle().Underline(true).Foreground(lipgloss.Color("#38BDF8"))
	codeStyle := r.NewStyle().Foreground(lipgloss.Color("#86EFAC"))
	boxStyle := r.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("#475569")).
		Padding(0, 2)

	var sb strings.Builder

	// 1. Gradient ASCII logo
	sb.WriteByte('\n')
	for i, line := range bbstackLogoLines {
		col := logoGradient[i%len(logoGradient)]
		sb.WriteString(r.NewStyle().Bold(true).Foreground(lipgloss.Color(col)).Render(line))
		sb.WriteByte('\n')
	}

	// 2. Tagline + version badge
	sb.WriteByte('\n')
	fmt.Fprintf(&sb, " %s  %s\n\n",
		taglineStyle.Render(root.Short),
		dimStyle.Render("v"+Version),
	)

	// 3. Usage
	sb.WriteString(sectionStyle.Render("USAGE"))
	sb.WriteByte('\n')
	fmt.Fprintf(&sb, "  %s\n\n", codeStyle.Render("bbstack [command]"))

	// 4. Grouped available commands (include any extra visible commands dynamically)
	visible := make(map[string]*cobra.Command)
	for _, c := range root.Commands() {
		if c.IsAvailableCommand() || c.Name() == "help" {
			visible[c.Name()] = c
		}
	}

	used := make(map[string]bool)
	var renderedGroups []struct {
		title string
		cmds  []*cobra.Command
	}
	for _, g := range rootCommandGroups {
		var list []*cobra.Command
		for _, name := range g.names {
			if c, ok := visible[name]; ok {
				list = append(list, c)
				used[name] = true
			}
		}
		if len(list) > 0 {
			renderedGroups = append(renderedGroups, struct {
				title string
				cmds  []*cobra.Command
			}{title: g.title, cmds: list})
		}
	}
	var extraNames []string
	for name := range visible {
		if !used[name] {
			extraNames = append(extraNames, name)
		}
	}
	if len(extraNames) > 0 {
		sort.Strings(extraNames)
		var list []*cobra.Command
		for _, name := range extraNames {
			list = append(list, visible[name])
		}
		renderedGroups = append(renderedGroups, struct {
			title string
			cmds  []*cobra.Command
		}{title: "Other", cmds: list})
	}

	sb.WriteString(sectionStyle.Render("AVAILABLE COMMANDS"))
	sb.WriteByte('\n')
	for gi, g := range renderedGroups {
		if gi > 0 {
			sb.WriteByte('\n')
		}
		fmt.Fprintf(&sb, "  %s\n", groupStyle.Render(g.title))
		for _, c := range g.cmds {
			padded := fmt.Sprintf("%-15s", c.Name())
			fmt.Fprintf(&sb, "    %s %s\n", cmdStyle.Render(padded), dimStyle.Render(c.Short))
		}
	}
	sb.WriteByte('\n')

	// 5. Flags
	sb.WriteString(sectionStyle.Render("FLAGS"))
	sb.WriteByte('\n')
	fmt.Fprintf(&sb, "  %s\n", dimStyle.Render("-h, --help      help for bbstack"))
	fmt.Fprintf(&sb, "  %s\n\n", dimStyle.Render("-v, --version   version for bbstack"))

	// 6. Quick start
	sb.WriteString(sectionStyle.Render("QUICK START"))
	sb.WriteByte('\n')
	fmt.Fprintf(&sb, "  %s\n\n", codeStyle.Render("bbstack init && bbstack setup all && bbstack dashboard"))

	// 7. Docs & support box
	docsBody := strings.Join([]string{
		fmt.Sprintf("%s  %s", cmdStyle.Render("GitHub:"), linkStyle.Render(repoGitHubURL)),
		fmt.Sprintf("%s  %s", cmdStyle.Render("Issues:"), linkStyle.Render(repoIssuesURL)),
		fmt.Sprintf("%s   %s", cmdStyle.Render("Guide:"), linkStyle.Render(repoGuideURL)),
		fmt.Sprintf("%s     %s", cmdStyle.Render("Tip:"), dimStyle.Render(`Use "bbstack <command> --help" for more information.`)),
	}, "\n")
	sb.WriteString(sectionStyle.Render("DOCS & SUPPORT"))
	sb.WriteByte('\n')
	sb.WriteString(boxStyle.Render(docsBody))
	sb.WriteByte('\n')

	return sb.String()
}

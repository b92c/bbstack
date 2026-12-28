package cli

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
)

var ansiCSIRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func TestRenderRootHelp_NoColorContainsLogoCommandsAndLinks(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	root := newRootCmd(AppHooks{ExtraCommands: RegisterAllCommands})

	var buf bytes.Buffer
	out := renderRootHelp(root, &buf, false)

	if strings.Contains(out, "\x1b[") {
		t.Fatalf("expected zero ANSI escape sequences when color=false, got:\n%q", out)
	}
	for _, want := range []string{
		"██████╗",
		"Local-First Context & Memory Control Plane for AI Agents",
		repoGitHubURL,
		repoIssuesURL,
		repoGuideURL,
		"QUICK START",
		"DOCS & SUPPORT",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected root help to contain %q, got:\n%s", want, out)
		}
	}
	for _, c := range root.Commands() {
		if c.IsAvailableCommand() || c.Name() == "help" {
			if !strings.Contains(out, c.Name()) {
				t.Fatalf("expected visible command %q in root help output", c.Name())
			}
		}
	}
}

func TestRenderRootHelp_ColorEmitsANSI(t *testing.T) {
	root := newRootCmd(AppHooks{ExtraCommands: RegisterAllCommands})
	var buf bytes.Buffer
	out := renderRootHelp(root, &buf, true)

	if !strings.Contains(out, "\x1b[") {
		t.Fatalf("expected ANSI escape sequences when color=true, got plain output:\n%s", out)
	}
	plain := ansiCSIRe.ReplaceAllString(out, "")
	if !strings.Contains(plain, repoGitHubURL) {
		t.Fatalf("expected GitHub URL in colored output:\n%s", plain)
	}
}

func TestRootHelp_AndSubcommandHelp(t *testing.T) {
	t.Setenv("NO_COLOR", "1")

	// Root with no args
	rootNoArgs := newRootCmd(AppHooks{ExtraCommands: RegisterAllCommands})
	var bufNoArgs bytes.Buffer
	rootNoArgs.SetOut(&bufNoArgs)
	rootNoArgs.SetArgs([]string{})
	if err := rootNoArgs.Execute(); err != nil {
		t.Fatalf("root no-args execute: %v", err)
	}
	if !strings.Contains(bufNoArgs.String(), "██████╗") || !strings.Contains(bufNoArgs.String(), repoGitHubURL) {
		t.Fatalf("expected banner and GitHub link on root no-args, got:\n%s", bufNoArgs.String())
	}

	// Root with --help
	rootFlag := newRootCmd(AppHooks{ExtraCommands: RegisterAllCommands})
	var bufFlag bytes.Buffer
	rootFlag.SetOut(&bufFlag)
	rootFlag.SetArgs([]string{"--help"})
	if err := rootFlag.Execute(); err != nil {
		t.Fatalf("root --help execute: %v", err)
	}
	if !strings.Contains(bufFlag.String(), "██████╗") || !strings.Contains(bufFlag.String(), repoIssuesURL) {
		t.Fatalf("expected banner and issues link on --help, got:\n%s", bufFlag.String())
	}

	// Subcommand --help must NOT include the full root ASCII logo, but MUST include Docs footer
	subCmd := newRootCmd(AppHooks{ExtraCommands: RegisterAllCommands})
	var bufSub bytes.Buffer
	subCmd.SetOut(&bufSub)
	subCmd.SetArgs([]string{"explain", "--help"})
	if err := subCmd.Execute(); err != nil {
		t.Fatalf("explain --help execute: %v", err)
	}
	if strings.Contains(bufSub.String(), "██████╗") {
		t.Fatalf("did not expect full root ASCII logo on subcommand help")
	}
	if !strings.Contains(bufSub.String(), "Docs: "+repoGitHubURL) {
		t.Fatalf("expected Docs footer on subcommand help, got:\n%s", bufSub.String())
	}
}

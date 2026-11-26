package main

import (
	"fmt"
	"os"

	"github.com/b92c/bbstack/internal/capture"
	"github.com/b92c/bbstack/internal/cli"
	"github.com/b92c/bbstack/internal/config"
	"github.com/b92c/bbstack/internal/embeddings"
	"github.com/b92c/bbstack/internal/mcpserver"
	"github.com/b92c/bbstack/internal/retrieval"
)

func main() {
	// Fast-path for lifecycle hooks: bypasses Cobra/TUI and embedding initialization for ~10ms cold-start.
	if len(os.Args) >= 2 && os.Args[1] == "hook" {
		if err := cli.RunHookFastPath(os.Args[2:], capture.HandleHook); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	var engine *retrieval.Engine
	hooks := cli.AppHooks{
		MemoryFactory: func(paths config.Paths) mcpserver.MemoryBackend {
			emb := embeddings.NewLazyLocalEmbedder("", paths.ModelsCacheDir())
			engine = retrieval.NewEngine(emb)
			return engine
		},
		ExtraCommands: cli.RegisterPhase2Commands,
	}

	err := cli.Execute(hooks)
	if engine != nil {
		engine.Close()
	}
	if err != nil {
		os.Exit(1)
	}
}

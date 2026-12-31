package main

import (
	"os"

	"github.com/agent-jit/agentjit/internal/compile"
	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/internal/ingest"
	"github.com/spf13/cobra"
)

var ingestCmd = &cobra.Command{
	Use:    "ingest",
	Short:  "Receive hook JSON on stdin and forward to daemon",
	Hidden: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		paths, err := config.DefaultPaths()
		if err != nil {
			return err
		}

		cfg, err := config.Load(paths.Config)
		if err != nil {
			cfg = config.DefaultConfig()
		}

		if adapter := os.Getenv("AJ_REPLAY"); adapter != "" {
			return ingest.IngestWithHook(os.Stdin, paths, cfg, func(event ingest.Event) error {
				return compile.FinishRepair(cmd.Context(), paths, event, adapter)
			})
		}
		return ingest.IngestFromReader(os.Stdin, paths, cfg)
	},
}

func init() {
	rootCmd.AddCommand(ingestCmd)
}

package main

import (
	"os"

	"github.com/agent-jit/agentjit/internal/compile"
	"github.com/agent-jit/agentjit/internal/config"
	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(&cobra.Command{
		Use:           "run NAME",
		Short:         "Run a reviewed program skill in the current project",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := config.DefaultPaths()
			if err != nil {
				return err
			}
			return compile.RunProgram(cmd.Context(), paths, args[0], os.Getenv("AJ_REPLAY"))
		},
	})
}

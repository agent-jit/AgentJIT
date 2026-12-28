package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/signal"

	"github.com/agent-jit/agentjit/internal/compile"
	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/prompts"
	"github.com/spf13/cobra"
)

var compileCmd = &cobra.Command{
	Use:     "compile",
	Short:   "Turn repeated coding workflows into reusable skills",
	Example: "  aj compile\n  aj compile --search my-skill.json\n  aj compile --search my-skill.json --apply",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		paths, err := config.DefaultPaths()
		if err != nil {
			return err
		}

		plan, err := cmd.Flags().GetString("search")
		if err != nil {
			return err
		}
		apply, err := cmd.Flags().GetBool("apply")
		if err != nil {
			return err
		}
		if plan != "" {
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			report, err := compile.Improve(ctx, paths, plan, apply)
			if report.Directory != "" {
				if encErr := json.NewEncoder(cmd.OutOrStdout()).Encode(report); encErr != nil {
					return encErr
				}
			}
			return err
		}
		if apply || cmd.Flags().Changed("search") {
			return fmt.Errorf("provide --search with a trusted plan file")
		}
		cfg, err := config.Load(paths.Config)
		if err != nil {
			return fmt.Errorf("loading config: %w", err)
		}

		return compile.RunCompile(paths, cfg, prompts.Compiler)
	},
}

func init() {
	compileCmd.Flags().String("search", "", "evaluate or improve one generated skill with a trusted JSON plan")
	compileCmd.Flags().Bool("apply", false, "install the selected revision after --search passes final checks")
	rootCmd.AddCommand(compileCmd)
}

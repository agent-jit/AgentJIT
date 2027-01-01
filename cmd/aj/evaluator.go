package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/agent-jit/agentjit/internal/compile"
	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/internal/evaluator"
	"github.com/spf13/cobra"
)

func init() {
	group := &cobra.Command{Use: "evaluator", Short: "Generate and compare shadow checks for a bundled skill"}
	var opt evaluator.Options
	var source bool
	build := &cobra.Command{
		Use: "build NAME", Short: "Infer output rules and optionally generate a shadow evaluator",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := config.DefaultPaths()
			if err != nil {
				return err
			}
			options := opt
			if source {
				options.Source = cmd.InOrStdin()
			}
			out, err := compile.BuildEvaluator(cmd.Context(), paths, args[0], options)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), string(out))
			return err
		},
	}
	f := build.Flags()
	f.StringArrayVar(&opt.Examples, "example", nil, "Successful case directory with output and optional request.md (repeat at least three times)")
	f.StringVar(&opt.Output, "output", "", "Relative artifact path (defaults to the single recorded test -s output)")
	f.BoolVar(&opt.Independent, "independent", false, "Add a separate input-based check without prior code or feedback")
	f.BoolVar(&opt.PromptOnly, "prompt", false, "Print the generator prompt without saving a profile")
	f.BoolVar(&source, "stdin", false, "Read the current agent's evaluator source from stdin")
	f.StringVar(&opt.Generator, "generator", "", "Trusted absolute executable reading the prompt and returning source")
	f.StringVar(&opt.Challenger, "challenger", "", "Trusted development challenger executable for one automatic revision")
	f.StringVar(&opt.Feedback, "feedback", "", "Revise the original checker using a development feedback file")
	build.MarkFlagsMutuallyExclusive("stdin", "prompt", "generator")

	var exit int
	check := &cobra.Command{
		Use: "check NAME", Short: "Compare checks against an already produced output in this directory",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := config.DefaultPaths()
			if err != nil {
				return err
			}
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}
			report, err := compile.CheckEvaluator(cmd.Context(), paths, args[0], os.Getenv("AJ_SHADOW_RUNNER"), cwd, exit)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(report)
		},
	}
	check.Flags().IntVar(&exit, "exit-code", 0, "Exit status of the original program")
	calibrate := &cobra.Command{
		Use: "calibrate NAME CASES.json", Short: "Measure independent checks on externally labeled groups for shadow comparison",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := config.DefaultPaths()
			if err != nil {
				return err
			}
			q, err := compile.CalibrateEvaluator(cmd.Context(), paths, args[0], args[1])
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(q)
		},
	}
	group.AddCommand(build, check, calibrate)
	rootCmd.AddCommand(group)
}

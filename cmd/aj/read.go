package main

import (
	"fmt"
	"strconv"

	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/internal/recovery"
	"github.com/spf13/cobra"
)

// Private protocol used by generated Bash scripts. Errors mean handoff.
// The decision helper never executes the supplied argv.
func init() {
	rootCmd.AddCommand(&cobra.Command{
		Use: "_read", Hidden: true, DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := config.DefaultPaths()
			if err != nil {
				return err
			}
			if len(args) == 3 && args[0] == "verify" {
				step, err := strconv.Atoi(args[2])
				if err != nil {
					return err
				}
				return recovery.Verify(paths, args[1], step, cmd.InOrStdin())
			}
			if len(args) == 2 && args[0] == "suspend" {
				return recovery.Suspend(paths, args[1])
			}
			if len(args) < 4 {
				return nil
			}
			step, err := strconv.Atoi(args[1])
			if err != nil {
				return err
			}
			code, err := strconv.Atoi(args[2])
			if err != nil {
				return err
			}
			result := recovery.Decide(paths, args[0], step, code, args[3:], cmd.InOrStdin())
			_, err = fmt.Fprint(cmd.OutOrStdout(), result)
			return err
		},
	})
}

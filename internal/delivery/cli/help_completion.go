package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// newHelpCmd replaces cobra's default help command, which prints
// "Unknown help topic" plus the full usage and still exits 0. An
// unknown topic is a usage error and must fail like one.
func newHelpCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command",
		Long: `Help provides help for any command in the application.
Simply type tamk help [path to command] for full details.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			target, _, err := cmd.Root().Find(args)
			if err != nil || target == nil {
				return fmt.Errorf("unknown help topic %q: run 'tamk --help' for the command list", strings.Join(args, " "))
			}
			// Find resolves a prefix of the path and leaves the rest
			// unmatched; "help build bogus" must not silently show
			// the build help.
			if len(args) > 0 && target == cmd.Root() {
				return fmt.Errorf("unknown help topic %q: run 'tamk --help' for the command list", strings.Join(args, " "))
			}
			if rest := unmatchedHelpArgs(target, args); len(rest) > 0 {
				return fmt.Errorf("unknown help topic %q: run 'tamk --help' for the command list", strings.Join(args, " "))
			}
			return target.Help()
		},
	}
}

// unmatchedHelpArgs returns the topic words that do not name target
// or one of its ancestors, in order.
func unmatchedHelpArgs(target *cobra.Command, args []string) []string {
	var path []string
	for c := target; c != nil && c.Parent() != nil; c = c.Parent() {
		path = append([]string{c.Name()}, path...)
	}
	if len(args) <= len(path) {
		for i, word := range args {
			if word != path[i] {
				return args[i:]
			}
		}
		return nil
	}
	return args[len(path):]
}

// newCompletionCmd is the shell-completion group with the same
// argument discipline as every other command: an unknown shell name
// is an error, not help with exit 0.
func newCompletionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "completion",
		Short: "Generate the autocompletion script for the specified shell",
		Long: `Generate the autocompletion script for tamk for the specified shell.
See each sub-command's help for details on how to use the generated script.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	shells := []struct {
		use   string
		short string
		gen   func(*cobra.Command) error
	}{
		{"bash", "Generate the autocompletion script for bash", func(root *cobra.Command) error {
			return root.GenBashCompletionV2(root.OutOrStdout(), true)
		}},
		{"zsh", "Generate the autocompletion script for zsh", func(root *cobra.Command) error {
			return root.GenZshCompletion(root.OutOrStdout())
		}},
		{"fish", "Generate the autocompletion script for fish", func(root *cobra.Command) error {
			return root.GenFishCompletion(root.OutOrStdout(), true)
		}},
		{"powershell", "Generate the autocompletion script for powershell", func(root *cobra.Command) error {
			return root.GenPowerShellCompletionWithDesc(root.OutOrStdout())
		}},
	}
	for _, shell := range shells {
		gen := shell.gen
		cmd.AddCommand(&cobra.Command{
			Use:   shell.use,
			Short: shell.short,
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				return gen(cmd.Root())
			},
		})
	}
	return cmd
}

package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// newHelpCmd replaces cobra's default help command, which prints
// "Unknown help topic" plus the full usage and still exits 0. An
// unknown topic is a usage error and must fail like one.
//
// A subcommand topic may be written with a hyphen or with a
// space: `tamk help device-use` and `tamk help device use` show
// the same help, for every subcommand in the tree.
func newHelpCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command",
		Long: `Help provides help for any command in the application.
Simply type tamk help [path to command] for full details. A
subcommand may be written with a hyphen instead of a space:
'tamk help device-use' is the same as 'tamk help device use'.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			root := cmd.Root()
			if len(args) == 0 {
				return root.Help()
			}
			if target := resolveHelpTopic(root, args); target != nil {
				return target.Help()
			}
			return unknownHelpTopic(root, args)
		},
	}
}

// resolveHelpTopic finds the command a help topic names, in
// either spelling (device use / device-use), or nil when the
// topic names nothing. The whole topic must match: "help build
// bogus" must not silently show the build help.
func resolveHelpTopic(root *cobra.Command, args []string) *cobra.Command {
	for _, path := range [][]string{args, hyphenPath(args)} {
		target, rest, err := root.Find(path)
		if err == nil && target != nil && target != root && len(rest) == 0 &&
			len(unmatchedHelpArgs(target, path)) == 0 {
			return target
		}
	}
	return nil
}

// hyphenPath expands hyphenated topic words into path segments:
// device-use -> [device use]. Command names carry no hyphen, so
// every hyphen is a separator.
func hyphenPath(args []string) []string {
	var path []string
	for _, arg := range args {
		path = append(path, strings.Split(arg, "-")...)
	}
	return path
}

// unknownHelpTopic is the one unknown-topic error: what was
// asked, the closest real topic when one is near (including the
// canonical form for a removed device spelling), and where the
// command list lives. Never the full help dumped as an error.
func unknownHelpTopic(root *cobra.Command, args []string) error {
	typed := strings.Join(args, " ")
	// Removed device spellings point at the flag form's help.
	if path := hyphenPath(args); len(path) == 2 && path[0] == deviceCommandName {
		switch path[1] {
		case "list", "ls":
			return fmt.Errorf("unknown help topic %q: listing is the --list flag now, covered in 'tamk help device'", typed)
		case "status":
			return fmt.Errorf("unknown help topic %q: status is plain 'tamk device', covered in 'tamk help device'", typed)
		case "connect":
			return fmt.Errorf("unknown help topic %q: connecting is the --connect flag now, covered in 'tamk help device'", typed)
		case "remove", "rm":
			return fmt.Errorf("unknown help topic %q: removing is the --remove flag now, covered in 'tamk help device'", typed)
		}
	}
	msg := fmt.Sprintf("unknown help topic %q.", typed)
	if near := closestName(strings.Join(hyphenPath(args), "-"), helpTopics(root)); near != "" {
		msg += fmt.Sprintf("\n  Did you mean 'tamk help %s'?", near)
	}
	msg += "\n  Run 'tamk --help' for the command list."
	return fmt.Errorf("%s", msg)
}

// helpTopics lists every help topic in hyphen spelling, for
// suggestions: build, device, device-use, libs-install, ...
func helpTopics(root *cobra.Command) []string {
	var topics []string
	var walk func(cmd *cobra.Command, prefix string)
	walk = func(cmd *cobra.Command, prefix string) {
		for _, sub := range cmd.Commands() {
			if sub.Hidden || sub.Name() == "help" {
				continue
			}
			topic := sub.Name()
			if prefix != "" {
				topic = prefix + "-" + sub.Name()
			}
			topics = append(topics, topic)
			walk(sub, topic)
		}
	}
	walk(root, "")
	return topics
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
		Args: groupArgs,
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
			Args:  noArgs(""),
			RunE: func(cmd *cobra.Command, args []string) error {
				return gen(cmd.Root())
			},
		})
	}
	return cmd
}

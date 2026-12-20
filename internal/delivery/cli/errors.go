package cli

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// One error format for the whole CLI: what went wrong in plain
// words, then the correct form when there is one. Library text
// (unknown command/flag, arg counts, parse failures) never reaches
// the user raw, and no error carries a date or time: the logger is
// initialized before execution starts, and every error returned by
// a command passes through humanizeError on its way out.

// Execute builds the root command and runs it, returning errors in
// the one human format. main prints the returned error once.
func Execute(ctx context.Context) error {
	return executeCommand(ctx, NewRootCmd())
}

func executeCommand(ctx context.Context, cmd *cobra.Command) error {
	// The caller prints the returned error once, in the human
	// format; the command tree must not also print it plus usage.
	// (A subcommand delegated inside the shell has no root above
	// it carrying these settings.)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetFlagErrorFunc(humanFlagError)
	executed, err := cmd.ExecuteContextC(ctx)
	if err != nil {
		return humanizeError(executed, err)
	}
	return nil
}

var (
	unknownCommandRe = regexp.MustCompile(`^unknown command "([^"]*)" for "([^"]*)"`)
	datePrefixRe     = regexp.MustCompile(`^\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2} (?:ERROR|WARN|INFO|DEBUG) `)
)

// humanizeError turns library-shaped errors into the CLI's own
// words. Errors the commands already wrote for the user pass
// through unchanged.
func humanizeError(cmd *cobra.Command, err error) error {
	msg := datePrefixRe.ReplaceAllString(err.Error(), "")
	if match := unknownCommandRe.FindStringSubmatch(msg); match != nil {
		return unknownCommandError(cmd, match[1], match[2])
	}
	// Flag parse errors normally arrive through humanFlagError;
	// this covers any path that bypassed it.
	if strings.HasPrefix(msg, "unknown flag:") ||
		strings.HasPrefix(msg, "unknown shorthand flag:") ||
		strings.HasPrefix(msg, "flag needs an argument:") ||
		strings.HasPrefix(msg, "invalid argument ") {
		return humanFlagError(cmd, errors.New(msg))
	}
	if msg != err.Error() {
		return errors.New(msg)
	}
	return err
}

func unknownCommandError(cmd *cobra.Command, typed, path string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "unknown command %q", typed)
	if path != "" && path != "tamk" {
		fmt.Fprintf(&b, " for '%s'", path)
	}
	b.WriteString(".")
	if cmd != nil {
		if suggestions := cmd.SuggestionsFor(typed); len(suggestions) > 0 {
			fmt.Fprintf(&b, "\n  Did you mean '%s %s'?", path, suggestions[0])
		}
	}
	help := "tamk --help"
	if path != "" {
		help = path + " --help"
	}
	fmt.Fprintf(&b, "\n  Run '%s' for the command list.", help)
	return errors.New(b.String())
}

// humanFlagError rewrites flag parse failures: which flag, what it
// needed, the closest real flag when one is near, and where the
// full list lives. The -p migration note rides along when the old
// password shorthand is what was typed.
func humanFlagError(cmd *cobra.Command, err error) error {
	msg := err.Error()
	path := "tamk"
	if cmd != nil && cmd.CommandPath() != "" {
		path = cmd.CommandPath()
	}
	helpHint := fmt.Sprintf("\n  Run '%s --help' to see its flags.", path)

	var out string
	switch {
	case strings.HasPrefix(msg, "unknown flag: --"):
		name := strings.TrimPrefix(msg, "unknown flag: --")
		out = fmt.Sprintf("unknown flag --%s for '%s'.", name, path)
		if near := closestName(name, flagNames(cmd)); near != "" {
			out += fmt.Sprintf("\n  Did you mean --%s?", near)
		}
		out += helpHint
	case strings.HasPrefix(msg, "unknown shorthand flag: "):
		// unknown shorthand flag: 'x' in -xyz
		rest := strings.TrimPrefix(msg, "unknown shorthand flag: ")
		letter := strings.Trim(strings.SplitN(rest, " ", 2)[0], "'")
		out = fmt.Sprintf("unknown flag -%s for '%s'.", letter, path)
		if letter == "p" {
			out += "\n  " + projectFlagMigrationNote
		}
		out += helpHint
	case strings.HasPrefix(msg, "flag needs an argument: "):
		name := strings.TrimPrefix(msg, "flag needs an argument: ")
		out = fmt.Sprintf("flag %s needs a value.\n  Usage: %s", name, usageLine(cmd))
	case strings.HasPrefix(msg, "invalid argument "):
		out = invalidFlagValueError(cmd, msg, path) + helpHint
	default:
		out = msg
	}
	return errors.New(out)
}

var invalidArgRe = regexp.MustCompile(`^invalid argument "([^"]*)" for "(?:-., )?--([^"]+)" flag`)

func invalidFlagValueError(cmd *cobra.Command, msg, path string) string {
	match := invalidArgRe.FindStringSubmatch(msg)
	if match == nil {
		return "invalid flag value for '" + path + "'."
	}
	value, name := match[1], match[2]
	kind := "a valid value"
	if cmd != nil {
		if flag := cmd.Flags().Lookup(name); flag != nil {
			switch flag.Value.Type() {
			case "int", "int64", "uint", "uint64":
				kind = "a whole number"
			case "float64":
				kind = "a number"
			case "bool":
				kind = "true or false"
			}
		}
	}
	return fmt.Sprintf("invalid value %q for --%s: expected %s.", value, name, kind)
}

func flagNames(cmd *cobra.Command) []string {
	if cmd == nil {
		return nil
	}
	seen := map[string]bool{}
	var names []string
	for _, set := range []*pflag.FlagSet{cmd.Flags(), cmd.InheritedFlags(), cmd.PersistentFlags()} {
		set.VisitAll(func(flag *pflag.Flag) {
			if !seen[flag.Name] && !flag.Hidden {
				seen[flag.Name] = true
				names = append(names, flag.Name)
			}
		})
	}
	sort.Strings(names)
	return names
}

func usageLine(cmd *cobra.Command) string {
	if cmd == nil {
		return "tamk [command]"
	}
	return cmd.UseLine()
}

// --- argument validators ---------------------------------------------
//
// These replace the library arg counters, whose messages
// ("accepts at most 1 arg(s), received 2") say nothing a user can
// act on. Each names the command, what it takes, what was given
// and the correct form.

func noArgs(hint string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return nil
		}
		msg := fmt.Sprintf("'%s' takes no arguments, but got %s.", cmd.CommandPath(), quoteArgs(args))
		if hint != "" {
			msg += "\n  " + hint
		}
		msg += "\n  Usage: " + cmd.UseLine()
		return errors.New(msg)
	}
}

// groupArgs is for command groups (libs, completion): a word that
// is not one of their subcommands is an unknown command, with a
// suggestion when a subcommand name is close.
func groupArgs(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	return unknownCommandError(cmd, args[0], cmd.CommandPath())
}

func maxArgs(n int, hint string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) <= n {
			return nil
		}
		msg := fmt.Sprintf("too many arguments for '%s': it takes at most %d, but got %d (%s).",
			cmd.CommandPath(), n, len(args), quoteArgs(args))
		if hint != "" {
			msg += "\n  " + hint
		}
		msg += "\n  Usage: " + cmd.UseLine()
		return errors.New(msg)
	}
}

func exactArgs(n int, what string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) == n {
			return nil
		}
		var msg string
		if len(args) < n {
			msg = fmt.Sprintf("'%s' needs %s.", cmd.CommandPath(), what)
		} else {
			msg = fmt.Sprintf("too many arguments for '%s': it takes %s, but got %d (%s).",
				cmd.CommandPath(), what, len(args), quoteArgs(args))
		}
		msg += "\n  Usage: " + cmd.UseLine()
		return errors.New(msg)
	}
}

func quoteArgs(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = fmt.Sprintf("%q", arg)
	}
	return strings.Join(quoted, ", ")
}

// closestName returns the candidate nearest to typed when it is
// plausibly what was meant: a prefix either way, or a small edit
// distance. Empty when nothing is close, so no wild guesses.
func closestName(typed string, candidates []string) string {
	best, bestDist, bestEdit := "", 1<<30, 1<<30
	for _, candidate := range candidates {
		if candidate == typed {
			continue
		}
		edit := editDistance(strings.ToLower(typed), strings.ToLower(candidate))
		dist := edit
		// A shared prefix is a strong signal only when it covers
		// most of what was typed: "i" means install, but
		// "device-usr" does not mean dev.
		if strings.HasPrefix(candidate, typed) ||
			(strings.HasPrefix(typed, candidate) && len(candidate)*2 >= len(typed)) {
			dist = min(dist, 1)
		}
		// Ties go to the smaller real edit distance, so
		// "device-usr" suggests device-use, not device.
		if dist < bestDist || (dist == bestDist && edit < bestEdit) {
			best, bestDist, bestEdit = candidate, dist, edit
		}
	}
	limit := 2
	if len(typed) > 6 {
		limit = 3
	}
	if bestDist <= limit {
		return best
	}
	return ""
}

func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// installArgs guards the one positional argument of
// `tamk install`: the QR page port. The classic mistake is
// `tamk install device 1`, meaning the --device flag; that gets
// the correct form with the id the user typed, not an arg count.
func installArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 && args[0] == deviceCommandName {
		id := "<id>"
		if len(args) > 1 {
			id = args[1]
		}
		return fmt.Errorf("to install to a device, use the --device flag: 'tamk install --device %s' (ids from 'tamk device --list').\n  The only positional argument is the QR page port, e.g. 'tamk install 8080'", id)
	}
	return maxArgs(1, "The only positional argument is the QR page port, e.g. 'tamk install 8080'; to install to a device use 'tamk install --device <id>'.")(cmd, args)
}

// logsArgs guards `tamk logs`, which takes no positional
// argument: `tamk logs device 1` means --device, same as install.
func logsArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 && args[0] == deviceCommandName {
		id := "<id>"
		if len(args) > 1 {
			id = args[1]
		}
		return fmt.Errorf("to show a device's logs, use the --device flag: 'tamk logs --device %s' (ids from 'tamk device --list')", id)
	}
	return noArgs("Pick the project with -p/--project and the device with --device <id>: 'tamk logs -p MyApp --device 1'.")(cmd, args)
}

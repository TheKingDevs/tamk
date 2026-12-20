package cli

import (
	"regexp"
	"strings"
	"testing"
)

// Every usage error speaks the CLI's own words: what went wrong,
// the correct form, a suggestion when one is close. No date or
// time, no library phrasing ("accepts at most 1 arg(s)",
// "Did you mean this?", "unknown shorthand flag").
func TestUsageErrorsAreHuman(t *testing.T) {
	date := regexp.MustCompile(`\d{4}/\d{2}/\d{2}|\d{2}:\d{2}:\d{2}`)
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"i"}, []string{`unknown command "i"`, "Did you mean 'tamk install'?"}},
		{[]string{"boguscmd"}, []string{`unknown command "boguscmd"`, "tamk --help"}},
		{[]string{"install", "device", "1"}, []string{"tamk install --device 1", "tamk device --list"}},
		{[]string{"install", "device"}, []string{"tamk install --device <id>"}},
		{[]string{"install", "notaport"}, []string{"invalid port", "tamk install --device <id>"}},
		{[]string{"logs", "device", "2"}, []string{"tamk logs --device 2"}},
		{[]string{"build", "--bogus"}, []string{"unknown flag --bogus", "tamk build --help"}},
		{[]string{"install", "--devic", "1"}, []string{"unknown flag --devic", "Did you mean --device?"}},
		{[]string{"install", "--device"}, []string{"flag --device needs a value", "Usage: tamk install"}},
		{[]string{"device", "--attempts", "x"}, []string{`invalid value "x" for --attempts`, "whole number"}},
		{[]string{"version", "extra"}, []string{"takes no arguments", `"extra"`}},
		{[]string{"run", "a.kt", "b.kt"}, []string{"too many arguments", "tamk run Main.kt"}},
		{[]string{"libs", "install"}, []string{"needs one library artifact"}},
		{[]string{"libs", "bogus"}, []string{`unknown command "bogus" for 'tamk libs'`}},
		{[]string{"help", "bogus"}, []string{`unknown help topic "bogus"`, "tamk --help"}},
		{[]string{"help", "device-usr"}, []string{"Did you mean 'tamk help device-use'?"}},
		{[]string{"device", "bogus"}, []string{`unknown command "bogus" for 'tamk device'`, "--list"}},
		{[]string{"device", "pir"}, []string{"Did you mean 'tamk device pair'?"}},
	}
	for _, tc := range cases {
		_, err := runTamk(t, tc.args...)
		if err == nil {
			t.Errorf("tamk %s: succeeded, want usage error", strings.Join(tc.args, " "))
			continue
		}
		msg := err.Error()
		if date.MatchString(msg) {
			t.Errorf("tamk %s: error carries a date/time: %q", strings.Join(tc.args, " "), msg)
		}
		for _, raw := range []string{"arg(s)", "Did you mean this?", "unknown shorthand", "flag needs an argument", "ERROR unknown"} {
			if strings.Contains(msg, raw) {
				t.Errorf("tamk %s: error leaks library text %q: %q", strings.Join(tc.args, " "), raw, msg)
			}
		}
		for _, want := range tc.want {
			if !strings.Contains(msg, want) {
				t.Errorf("tamk %s: error %q missing %q", strings.Join(tc.args, " "), msg, want)
			}
		}
	}
}

// The removed device spellings answer with the canonical form,
// with the user's own target filled in.
func TestDeviceRemovedSpellingsMigrate(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"device", "list"}, "tamk device --list"},
		{[]string{"device", "ls"}, "tamk device --list"},
		{[]string{"device", "status"}, "plain 'tamk device'"},
		{[]string{"device", "connect", "192.168.0.10:37123"}, "tamk device --connect 192.168.0.10:37123"},
		{[]string{"device", "connect", "--method", "usb"}, "tamk device --connect --method usb"},
		{[]string{"device", "connect"}, "tamk device --connect"},
		{[]string{"device", "remove", "1"}, "tamk device --remove 1"},
		{[]string{"device", "rm", "2"}, "tamk device --remove 2"},
		{[]string{"help", "device-list"}, "tamk help device"},
		{[]string{"help", "device", "connect"}, "tamk help device"},
	}
	for _, tc := range cases {
		_, err := runTamk(t, tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("tamk %s error = %v, want migration to %q", strings.Join(tc.args, " "), err, tc.want)
		}
	}
}

// Help topics work hyphenated for every subcommand in the final
// surface, and identically in the space form.
func TestHelpHyphenTopics(t *testing.T) {
	topics := []string{
		"device-pair", "device-disconnect", "device-use", "device-methods",
		"libs-list", "libs-install", "libs-remove", "libs-installed", "libs-classpath",
		"completion-bash", "completion-zsh", "completion-fish", "completion-powershell",
	}
	for _, topic := range topics {
		hyphen, err := runTamk(t, "help", topic)
		if err != nil {
			t.Errorf("tamk help %s: %v", topic, err)
			continue
		}
		space, err := runTamk(t, append([]string{"help"}, strings.Split(topic, "-")...)...)
		if err != nil {
			t.Errorf("tamk help %s (space form): %v", topic, err)
			continue
		}
		if hyphen != space || hyphen == "" {
			t.Errorf("tamk help %s: hyphen and space forms differ", topic)
		}
	}
	// The device help itself, both ways.
	for _, args := range [][]string{{"help", "device"}, {"device", "--help"}} {
		out, err := runTamk(t, args...)
		if err != nil || !strings.Contains(out, "tamk device --list") {
			t.Errorf("tamk %s = %v, output missing canonical forms", strings.Join(args, " "), err)
		}
	}
}

// One canonical form per device action in the command tree:
// plain device, --list, --connect, --remove, and the four
// subcommands that have no flag form. Nothing else.
func TestDeviceSurfaceIsDeduplicated(t *testing.T) {
	root := NewRootCmd()
	var deviceNames []string
	for _, cmd := range root.Commands() {
		if cmd.Name() != "device" {
			continue
		}
		for _, sub := range cmd.Commands() {
			deviceNames = append(deviceNames, sub.Name())
			if len(sub.Aliases) > 0 {
				t.Errorf("device %s still has aliases %v", sub.Name(), sub.Aliases)
			}
		}
		for _, flag := range []string{"list", "connect", "remove"} {
			if cmd.Flags().Lookup(flag) == nil {
				t.Errorf("device --%s flag missing", flag)
			}
		}
	}
	want := "disconnect,methods,pair,use"
	if got := strings.Join(deviceNames, ","); got != want {
		t.Errorf("device subcommands = %s, want %s", got, want)
	}
}

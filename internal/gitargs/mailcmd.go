// Package gitargs reads arguments of git that more than one tool of this repository reads, so that they read
// them alike.
package gitargs

import (
	"slices"
	"strings"
)

// mailCommandOptions are the options of git send-email whose value it runs: through a shell for the commands
// (to, cc, header, sendmail), as a program for the mail server (--smtp-server takes a host or the path of a
// sendmail-like program, the twin of sendemail.smtpServer).
var mailCommandOptions = []string{"to-cmd", "cc-cmd", "header-cmd", "sendmail-cmd", "smtp-server"}

// mailOtherOptions are the send-email options that a name which starts one of mailCommandOptions can equal:
// Getopt::Long takes the option a name spells in full over any it abbreviates.
var mailOtherOptions = []string{"to", "cc"}

// IsMailCommandFlag is true for one of the send-email options whose value it runs, with one or two dashes,
// glued to its value or not, in any letter case, or for a name of two characters or more that starts one and
// is not another option: Getopt::Long ignores case and takes an abbreviation. The shortest abbreviation that
// names one is longer for most of them (`--to-c` is ambiguous with `--to-cover`), so this refuses more than
// send-email runs.
func IsMailCommandFlag(arg string) bool {
	if !strings.HasPrefix(arg, "-") {
		return false
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
	name = strings.ToLower(name)
	if len(name) < 2 || slices.Contains(mailOtherOptions, name) {
		return false
	}
	for _, option := range mailCommandOptions {
		if strings.HasPrefix(option, name) {
			return true
		}
	}
	return false
}

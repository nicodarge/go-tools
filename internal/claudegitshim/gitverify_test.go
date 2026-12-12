package claudegitshim

import (
	"strings"
	"testing"
)

func TestSkipsHooks(t *testing.T) {
	tests := []struct {
		sub  string
		args string
		want bool
	}{
		// the option and every abbreviation git accepts
		{"push", "--no-verify", true},
		{"push", "origin main --no-verify", true},
		{"push", "--no-verif origin", true},
		{"push", "--no-veri", true},
		{"push", "--no-ver", true},
		{"push", "--no-ve", true},
		{"push", "--no-v", true},
		{"push", "--no", true},
		{"push", "--n", true},
		{"commit", "--no-verify -m x", true},
		{"commit", "-m x --no-veri", true},
		{"merge", "--no-verify topic", true},
		{"merge", "--no-verif topic", true},
		{"am", "--no-verify", true},
		{"am", "--no-veri patch.mbox", true},
		{"rebase", "--no-verify main", true},
		{"rebase", "--no-veri main", true},
		{"cherry-pick", "--no-verify abc", true},
		// -n, by what the subcommand means by it
		{"commit", "-n", true},
		{"commit", "-nm msg", true},
		{"commit", "-an", true},
		{"commit", "-anm msg", true},
		{"commit", "-m msg -n", true},
		{"am", "-n", true},
		{"push", "-n", false},
		{"push", "-nu origin", false},
		{"merge", "-n topic", false},
		{"rebase", "-n main", false},
		{"cherry-pick", "-n abc", false},
		// last of --no-verify and --verify wins
		{"commit", "--no-verify --verify", false},
		{"commit", "--verify --no-verify", true},
		{"commit", "-n --verify", false},
		{"push", "--no-verify --verify", false},
		{"push", "--no-verify --no-no-verify", false},
		{"push", "--no-verify --ver", true},
		// the value of an option is not an option
		{"commit", "-m -n", false},
		{"commit", "-mn", false},
		{"commit", "--message --no-verify", false},
		{"commit", "--message=--no-verify", false},
		{"commit", "-F -n", false},
		{"commit", "-C HEAD", false},
		{"commit", "-uno -n", true},
		{"push", "-o -n origin", false},
		{"push", "--push-option --no-verify origin", false},
		{"push", "--push-option=x --no-verify", true},
		{"rebase", "-x true --no-verify", true},
		// nothing but a literal -- ends the options
		{"commit", "-m x -- --no-verify", false},
		{"push", "origin -- --no-verify", false},
		{"push", "-- origin", false},
		// other options and subcommands
		{"push", "--force-with-lease origin main", false},
		{"push", "--no-thin origin", false},
		{"commit", "--no-edit --amend", false},
		{"commit", "--no-post-rewrite", false},
		{"merge", "--no-ff --no-commit topic", false},
		{"rebase", "--no-ff main", false},
		{"merge", "--verify-signatures topic", false},
		{"commit", "", false},
		{"status", "--no-verify", false},
	}
	for _, tc := range tests {
		t.Run(tc.sub+" "+tc.args, func(t *testing.T) {
			if got := skipsHooks(tc.sub, strings.Fields(tc.args)); got != tc.want {
				t.Fatalf("skipsHooks(%s, %q) = %v, want %v", tc.sub, tc.args, got, tc.want)
			}
		})
	}
}

func TestResolveLong(t *testing.T) {
	spec := gitSpecs["commit"]
	tests := []struct {
		name string
		want argKind
	}{
		{"message", kindRequired},
		{"messag", kindRequired},
		{"mess", kindRequired},
		{"no-message", kindNone},
		{"gpg-sign", kindOptional},
		{"gpg", kindOptional},
		{"all", kindNone},
		{"a", kindNone}, // ambiguous
		{"unknown", kindNone},
		{"trailer", kindRequired},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveLong(spec, tc.name); got != tc.want {
				t.Fatalf("resolveLong(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

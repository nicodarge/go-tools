package claudegitshim

import (
	"slices"
	"strings"
	"testing"
)

func TestParseGitGlobals(t *testing.T) {
	tests := []struct {
		name        string
		args        string
		wantGlobals string
		wantSub     string
		wantRest    string
		wantInfo    bool
		wantExec    bool
		wantErr     bool
	}{
		{"plain", "push origin main", "", "push", "origin main", false, false, false},
		{"-C", "-C /tmp/x push", "-C /tmp/x", "push", "", false, false, false},
		{"-c", "-c core.hooksPath=/x push -n", "-c core.hooksPath=/x", "push", "-n", false, false, false},
		{"both and a flag", "-C a -c k=v --no-pager push", "-C a -c k=v", "push", "", false, false, false},
		{"--config-env value", "--config-env k=V commit", "--config-env k=V", "commit", "", false, false, false},
		{"--config-env glued", "--config-env=k=V commit", "--config-env=k=V", "commit", "", false, false, false},
		{"--git-dir glued", "--git-dir=/g --work-tree /w push", "--git-dir=/g --work-tree /w", "push", "", false, false, false},
		{"--namespace", "--namespace n push", "--namespace n", "push", "", false, false, false},
		{"--exec-path glued", "--exec-path=/e push", "--exec-path=/e", "push", "", false, true, false},
		{"paginate is dropped", "-p --paginate -P push", "", "push", "", false, false, false},
		{"flags", "--bare --no-replace-objects --literal-pathspecs push", "--bare --no-replace-objects --literal-pathspecs", "push", "", false, false, false},
		{"version", "--version", "", "", "", true, false, false},
		{"help", "--help push", "", "", "", true, false, false},
		{"-h", "-h", "", "", "", true, false, false},
		{"--exec-path alone", "--exec-path", "", "", "", true, false, false},
		{"nothing", "", "", "", "", false, false, false},
		{"-C without a value", "-C", "", "", "", false, false, true},
		{"unknown option", "--frobnicate push", "", "", "", false, false, true},
		{"-C glued is not an option", "-C/x push", "", "", "", false, false, true},
		{"-- before the subcommand", "-- push", "", "", "", false, false, true},
		{"value of -c named like the subcommand", "-c push status", "-c push", "status", "", false, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cmd, err := parseGitGlobals(strings.Fields(tc.args))
			if (err != nil) != tc.wantErr {
				t.Fatalf("error %v, want error %v", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			if !slices.Equal(cmd.globals, strings.Fields(tc.wantGlobals)) || cmd.sub != tc.wantSub ||
				!slices.Equal(cmd.rest, strings.Fields(tc.wantRest)) || cmd.info != tc.wantInfo || cmd.execPath != tc.wantExec {
				t.Fatalf("got %+v", cmd)
			}
		})
	}
}

func TestSplitCmdline(t *testing.T) {
	tests := []struct {
		in      string
		want    []string
		wantErr bool
	}{
		{"push --no-verify", []string{"push", "--no-verify"}, false},
		{"  commit   -v  ", []string{"commit", "-v"}, false},
		{`commit -m "two words"`, []string{"commit", "-m", "two words"}, false},
		{`commit -m 'it'`, []string{"commit", "-m", "it"}, false},
		{`log --format=%h\ %s`, []string{"log", "--format=%h %s"}, false},
		{`-c core.hooksPath=/x push`, []string{"-c", "core.hooksPath=/x", "push"}, false},
		{`push "unclosed`, nil, true},
		{`push \`, nil, true},
		{"", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			got, err := splitCmdline(tc.in)
			if (err != nil) != tc.wantErr || !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, %v; want %q, error %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

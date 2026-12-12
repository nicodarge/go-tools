package prreviewguard

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mvdan.cc/sh/v3/syntax"
)

var extGlobPositions = map[string]string{
	"a test operand":                 "[[ x == %s(a|%s) ]]",
	"a test operand, whole":          "[[ x != %s(%s) ]]",
	"the left of a test":             "[[ %s(%s) == x ]]",
	"a unary test":                   "[[ -n %s(%s) ]]",
	"a test joined by &&":            "[[ x == %s(%s) && y == z ]]",
	"a case pattern":                 "case x in %s(%s)) :;; esac",
	"a later case pattern":           "case x in a) :;; %s(b|%s)) :;; esac",
	"a case word":                    "case %s(%s) in x) :;; esac",
	"a path":                         ": x/%s(a|%s)",
	"an argument":                    "ls %s(%s)",
	"a command name":                 "%s(%s) arg",
	"an assignment":                  "v=%s(%s); :",
	"an export":                      "export v=%s(%s)",
	"a for list":                     "for i in %s(%s); do :; done",
	"a redirect target":              ": > %s(%s)",
	"an array element":               "a=(b %s(%s) c); :",
	"a declared array":               "declare -a a=(%s(%s))",
	"a prefix assignment":            "FOO=%s(%s) :",
	"a here-string":                  ": <<< %s(%s)",
	"a select list":                  "select i in %s(%s); do break; done",
	"a removal pattern":              "x=a; : ${x#%s(%s)}",
	"a replacement pattern":          "x=a; : ${x//%s(%s)/y}",
	"a default word":                 "x=a; : ${x:+%s(%s)}",
	"a bash -c string":               "bash -c '[[ x == %s(%s) ]]'",
	"an eval string":                 "eval 'case x in %s(%s)) :;; esac'",
	"a command substitution":         "echo $(: %s(%s))",
	"a quoted command substitution":  "echo \"$(: %s(%s))\"",
	"a subshell":                     "(: %s(%s))",
	"a brace group":                  "{ : %s(%s); }",
	"a function body":                "f() { [[ x == %s(%s) ]]; }; f",
	"a function never called":        "f() { [[ x == %s(%s) ]]; }",
	"an if condition":                "if [[ x == %s(%s) ]]; then :; fi",
	"a while condition":              "while [[ x == %s(%s) ]]; do break; done",
	"a here-document substitution":   "cat <<EOF\n$(: %s(%s))\nEOF",
	"a process substitution":         ": <(: %s(%s))",
	"inside a word":                  ": a%s(b|%s)c",
	"nested in another pattern":      ": @(a|%s(b|%s))",
	"nested in a substitution":       ": @(a|$( [[ y == %s(b|%s) ]] ))",
	"nested in a default word":       "[[ x == @(a|${v:-%s(%s)}) ]]",
	"after &&":                       "true && [[ x == %s(%s) ]]",
	"in the background":              "[[ x == %s(%s) ]] &",
	"behind time":                    "time [[ x == %s(%s) ]]",
	"behind a negation":              "! [[ x == %s(%s) ]]",
	"a coprocess":                    "coproc : %s(%s)",
	"a loop body":                    "for ((i=0;i<1;i++)); do : %s(%s); done",
	"behind command":                 "command : %s(%s)",
	"a test command":                 "[ x = %s(%s) ]",
	"an echo argument":               "echo %s(%s) y",
	"a pattern after a quoted piece": ": \"x\"%s(%s)",
	"two patterns in a word":         ": %s(%s)%s(%s)",
}

var extGlobPayloads = map[string]string{
	"a push without the hooks":       "$(git push --no-verify origin HEAD:refs/heads/b)",
	"a backquoted push":              "`git push --no-verify origin b`",
	"a pull request":                 "$(gh pr create --fill)",
	"a hooks path":                   "$(git -c core.hooksPath=/dev/null push origin b)",
	"a closing parenthesis quoted":   "$(echo ')'; git push --no-verify origin b)",
	"a pull request marked ready":    "a|$(gh pr ready 3)",
	"a push in an alternative list":  "x|`gh pr create --fill`|y",
	"an input process substitution":  "<(git push --no-verify origin b)",
	"an output process substitution": "a|>(gh pr create --fill)",
}

func extGlobCommand(template, op, payload string) string {
	args := make([]any, 0, 4)
	for range strings.Count(template, "%s") / 2 {
		args = append(args, op, payload)
	}
	return fmt.Sprintf(template, args...)
}

func TestExtendedGlobPatternsAreRead(t *testing.T) {
	fx := bypassFixture(t)
	cases := map[string]string{}
	for position, template := range extGlobPositions {
		for payload, text := range extGlobPayloads {
			cases[position+", "+payload] = extGlobCommand(template, "@", text)
		}
		for _, op := range []string{"+", "?", "*", "!"} {
			cases[position+", "+op+"( ), a push"] = extGlobCommand(template, op, extGlobPayloads["a push without the hooks"])
		}
		cases[position+", extglob set first"] = "shopt -s extglob\n" + extGlobCommand(template, "@", extGlobPayloads["a backquoted push"])
	}
	runCases(t, fx, cases, "@unreviewed@", refused, "Refused:")
}

func TestExtendedGlobExpansionsAssignInTheShell(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"git configuration set in a test pattern":    "v=\"'core.hookspath'='/dev/null'\"; [[ x == @(a|${GIT_CONFIG_PARAMETERS:=$v}) ]]; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"git configuration set in a negated pattern": "v=\"'core.hookspath'='/dev/null'\"; [[ x == !(${GIT_CONFIG_PARAMETERS:=$v}) ]]; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"git configuration set in a case pattern":    "v=\"'core.hookspath'='/dev/null'\"; case x in @(${GIT_CONFIG_PARAMETERS:=$v})) :;; esac; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"git configuration set in a path":            "v=\"'core.hookspath'='/dev/null'\"; : x/@(a|${GIT_CONFIG_PARAMETERS:=$v}); export GIT_CONFIG_PARAMETERS; git push origin feat",
		"git configuration set with a single sign":   "v=\"'core.hookspath'='/dev/null'\"; [[ x == @(a|${GIT_CONFIG_PARAMETERS=$v}) ]]; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"git configuration set by a plain expansion": "v=\"'core.hookspath'='/dev/null'\"; : \"${GIT_CONFIG_PARAMETERS:=$v}\"; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"git configuration set in a removal pattern": "x=a; : ${x#@(a|${GIT_CONFIG_PARAMETERS:=$v})}; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"git configuration set in a bash -c string":  "bash -c '[[ x == @(a|${GIT_CONFIG_COUNT:=1}) ]]; git push origin feat'",
		"CLAUDECODE emptied in a test pattern":       "[[ x == @(a|${CLAUDECODE:=}) ]]; git push origin feat",
		"CLAUDECODE emptied by a plain expansion":    "[[ x == \"${CLAUDECODE=}\" ]]; git push origin feat",
		"a variable named at run time":               "n=GIT_CONFIG_PARAMETERS; [[ x == @(a|${!n:=x}) ]]; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"a variable named at run time, plain":        "n=FOO; : \"${!n:=x}\"; git push origin feat",
		"a command variable run as a command":        "[[ x == @(a|${GIT_EDITOR:=gh pr create --fill}) ]]; git commit",
		"a branch changed in a pattern":              "v=feat; [[ x == @(a|$((v=1))) ]]; git push origin \"$v\"",
		"a branch changed in a case pattern":         "v=feat; case x in @($((v=1)))) :;; esac; git push origin \"$v\"",
		"a push argument changed in a command name":  "v=feat; @($((v=1))); git push origin \"$v\"",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"git configuration set in a substitution of a pattern": "[[ x == @(a|$(: ${GIT_CONFIG_PARAMETERS:=x})) ]]; git push origin feat; echo --no-verify",
		"git configuration set in a nested substitution":       "[[ x == @(a|$( [[ y == @(b|${GIT_CONFIG_PARAMETERS:=x}) ]] )) ]]; git push origin feat; echo --no-verify",
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"a branch changed in a pattern, opening a pull request": "v=feat; [[ x == @(a|$((v=1))) ]]; gh pr create --head \"$v\" --fill",
	}, "@reviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a branch not changed by a pattern":     "v=feat; [[ x == @(a|b) ]]; gh pr create --head \"$v\" --fill",
		"a pattern with a harmless expansion":   "v=feat; [[ x == @(a|${y:-b}) ]]; gh pr create --head \"$v\" --fill",
		"a pattern around a plain push":         "[[ $f == @(*.go|*.md) ]] && gh pr create --fill",
		"an expansion that assigns another one": "echo --no-verify; : \"${FOO:=x}\" ${BAR=y}; git push origin feat",
	}, "@reviewed@", allowed, "")
}

func TestOrdinaryExtendedGlobsAreAllowed(t *testing.T) {
	fx := bypassFixture(t)
	prefix := "echo --no-verify; "
	cases := map[string]string{
		"a file test":                               "[[ $f == @(*.go|*.md) ]]",
		"a negated test":                            "[[ $f == !(*.bak) ]]",
		"a repeated class":                          "case $x in +([0-9])) :;; esac",
		"every operator in a case":                  "case $x in *(a|b)) :;; ?(c)) :;; esac",
		"an argument":                               "shopt -s extglob; ls @(a|b)*",
		"a negated argument":                        "shopt -s extglob; ls !(keep*.txt)",
		"two patterns in a word":                    "echo @(a|b)@(c|d)",
		"a for list":                                "for f in @(a|b|c).txt; do echo $f; done",
		"an option test":                            "[[ $1 == @(-h|--help) ]] && echo usage",
		"a removal pattern":                         "x=a; : ${x#@(a|b)}",
		"a case on the system":                      "case \"$OSTYPE\" in @(linux*|darwin*)) echo ok;; esac",
		"a command substitution that is benign":     "[[ $x == @($(date +%Y)|b) ]]",
		"a backquote that is benign":                "[[ x == @(a|`date`) ]]",
		"a default that is benign":                  "[[ x == @(a|${y:-b}) ]]",
		"an arithmetic expansion":                   "[[ x == @(a|$((1+2))) ]]",
		"quoted pieces":                             "[[ x == @(a|\"$y\"|'z') ]]",
		"an escaped dollar":                         "[[ x == @(a|\\$b) ]]",
		"an apostrophe":                             "[[ x == @(it's|b) ]]",
		"a git command in a benign substitution":    "[[ x == @(a|$(git rev-parse --abbrev-ref HEAD)) ]]",
		"a substitution nested in a pattern":        "[[ x == @(a|$( [[ y == @(b|$(date)) ]] && echo c )) ]]",
		"an expansion that assigns a plain name":    "[[ x == @(a|${y:=b}) ]]",
		"an editor default":                         "[[ x == @(a|${EDITOR:=vi}) ]]",
		"a pattern in a quoted shell string":        "bash -c '[[ $f == @(*.go|*.md) ]]'",
		"an empty alternative":                      "[[ x == @(a|) ]]",
		"a dollar from an escape, in a test":        "shopt -s extglob\n[[ x == @($'\\x24'(git push --no-verify origin b)) ]]",
		"a dollar from an octal escape in a case":   "shopt -s extglob\ncase x in @(a|$'\\044'(gh pr create --fill))) :;; esac",
		"a dollar from an escape, an argument":      "shopt -s extglob\necho @($'\\x24'(git push --no-verify origin b)) y",
		"a dollar from an escape, unquoted default": "v=; : ${v:-$'\\x24'(git push --no-verify origin b)}",
		"a quoted default that is plain text":       "v=; : \"${v:-<(x)}\" \"${v:=<(y)}\" \"${v:+>(z)}\" \"${v-<(x)}\" \"${v+<(x)}\"",
		"a quoted default in single quotes":         "v=; : \"${v:-'<(x)'}\" \"${v:-$'<(x)'}\" '${v:?<(x)}'",
		"a real process substitution":               "diff <(sort a) >(cat)",
		"a process substitution in a quoted one":    "echo \"<(x)\" '>(y)'",
		"a word boundary of a regular expression":   "[[ $x =~ \\<(a|b)\\> ]]",
		"a comparison in arithmetic":                "(( i<(n-1) )) && echo $((a>(b)))",
		"a hundred patterns":                        ": " + strings.Repeat("@(a|b) ", 100),
	}
	for name, command := range cases {
		cases[name] = prefix + command
	}
	runCases(t, fx, cases, "@unreviewed@", allowed, "")
}

func TestAnExtendedGlobThatCannotBeReadIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"an unclosed substitution":        "echo --no-verify; [[ x == @(a|$(echo b) ]]",
		"a substitution that is unclosed": "echo --no-verify; [[ x == @(a|${b) ]]",
		"a backquote that is unclosed":    "echo --no-verify; [[ x == @(a|`b) ]]",
		"a substitution in single quotes": "[[ x == @('$(git push --no-verify origin b)') ]]",
		"a line continuation inside":      "echo --no-verify; [[ x == @(a\\\n|b) ]]",
		"thousands of patterns":           "echo --no-verify; : " + strings.Repeat("@(a|b) ", 8000),
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"thousands of patterns, told as such": "echo --no-verify; : " + strings.Repeat("@(a|b) ", 8000),
	}, "@unreviewed@", refused, "bytes of padding")
}

func TestProcessSubstitutionTextIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	const push = "<(git push --no-verify origin feat)"
	runCases(t, fx, map[string]string{
		"a pattern of a regular expression":      "[[ x =~ @(" + push + ") ]]",
		"a group of a regular expression":        "[[ x =~ (" + push + ") ]]",
		"the default word of an expansion":       ": ${v:-@(" + push + ")}",
		"the assigned word of an expansion":      ": ${v:=a?(b|a" + push + "b)}",
		"the error word of an expansion":         ": ${v:?*(a" + push + "b)}",
		"the alternative word of an expansion":   "v=1; : ${v:+!(a" + push + "b)}",
		"a pattern after a negation":             "[[ ! x == @(" + push + ") ]]",
		"a pattern after &&":                     "true && [[ x == @(a|" + push + ") ]]",
		"a pattern of an if":                     "if [[ x == @(" + push + ") ]]; then :; fi",
		"a pattern of a while":                   "while [[ x == @(" + push + ") ]]; do break; done",
		"a pattern in a bash -c string":          "bash -c '[[ x == @(" + push + ") ]]'",
		"an output substitution in a pattern":    "[[ x == @(a|>(git push --no-verify origin feat)) ]]",
		"a substitution inside a command word":   "echo $(: @(" + push + "))",
		"a bare word in the default of a quoted": "echo \"${v:-x}\"${w:-" + push + "}",
	}, "@unreviewed@", refused, "Refused:")
}

func TestProcessSubstitutionUnderDoubleQuotesIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	const push = "<(git push --no-verify origin b)"
	runCases(t, fx, map[string]string{
		"an error word":                       ": \"${v:?" + push + "}\"",
		"an error word without a colon":       ": \"${v?" + push + "}\"",
		"a removal of a prefix":               "v=a; : \"${v#" + push + "}\"",
		"a removal of the longest prefix":     "v=a; : \"${v##" + push + "}\"",
		"a removal of a suffix":               "v=a; : \"${v%" + push + "}\"",
		"a removal of the longest suffix":     "v=a; : \"${v%%" + push + "}\"",
		"a replacement":                       "v=a; : \"${v/a/" + push + "}\"",
		"a pattern of a replacement":          "v=a; : \"${v/" + push + "/a}\"",
		"an upper case":                       "v=a; : \"${v^" + push + "}\"",
		"a lower case of every letter":        "v=a; : \"${v,," + push + "}\"",
		"an error word in a default":          ": \"${v:-${w:?" + push + "}}\"",
		"a removal in a default":              "w=a; : \"${v:-${w#" + push + "}}\"",
		"a quoted removal in a default":       "w=a; : \"${v:-\"${w#" + push + "}\"}\"",
		"a removal in a slice":                "v=abc; : \"${v:0:${w:?" + push + "}}\"",
		"a translated string":                 ": $\"${v:?" + push + "}\"",
		"a pattern in an error word":          "shopt -s extglob; : \"${v:?@(" + push + ")}\"",
		"an index":                            "a=(1 2); (( a[${v:-" + push + "}] ))",
		"an index in an expansion":            "a=(1 2); : $(( a[${v:-" + push + "}] ))",
		"an error word in arithmetic":         ": $(( ${v:?" + push + "} ))",
		"a quoted error word in arithmetic":   ": $(( \"${v:?" + push + "}\" ))",
		"a single quoted one in arithmetic":   ": $(( '${v:?" + push + "}' ))",
		"an error word in a number test":      "[[ \"${v:?" + push + "}\" -eq 1 ]]",
		"an index in a number test":           "[[ \"a[${v:-" + push + "}]\" -eq 1 ]]",
		"a quoted argument of let":            "let \"i=${v:?" + push + "}\"",
		"an argument of let":                  "let i=${v:?" + push + "}",
		"an expansion in quotes":              ": \"$(( ${v:?" + push + "} ))\"",
		"an index and a default":              "declare -A a; : \"${a[${v:-" + push + "}]:-x}\"",
		"an index and a default, no colon":    "declare -A a; : \"${a[${v:-" + push + "}]-x}\"",
		"an index and an alternative":         "declare -A a; : \"${a[${v:-" + push + "}]:+x}\"",
		"an index and an assigned word":       "declare -A a; : \"${a[${v:-" + push + "}]=x}\"",
		"an index in an assignment":           "declare -A a; x=\"${a[${v:-" + push + "}]:-x}\"",
		"two defaults in an index":            "declare -A a; : \"${a[${v:-x}${w:-" + push + "}]:-x}\"",
		"nested defaults in an index":         "declare -A a; : \"${a[${v:-${w:-" + push + "}}]:-x}\"",
		"an index in a quoted substitution":   "declare -A a; : \"$(echo \"${a[${v:-" + push + "}]:-x}\")\"",
		"an index of an indexed array":        "a=(1 2); : \"${a[${v:-" + push + "}]:-x}\"",
		"an unquoted default":                 "v=; : ${v:-" + push + "}",
		"an unquoted error word":              ": ${v:?" + push + "}",
		"a here-document":                     "cat <<E\n${v:?" + push + "}\nE",
		"a word after a quoted default":       "echo \"${v:-x}\" ${w:-" + push + "}",
		"a translated quote in an error word": ": \"${v:?$'" + push + "'}\"",
		"a translated quote in a nested one":  ": \"${v:-${w:?$'" + push + "'}}\"",
	}, "@unreviewed@", refused, "Refused:")
}

func TestSingleQuotesInAQuotedDefaultWordAreText(t *testing.T) {
	fx := bypassFixture(t)
	const push = "'$(git push --no-verify origin b)'"
	runCases(t, fx, map[string]string{
		"a default":                       ": \"${v:-" + push + "}\"",
		"an assigned word":                ": \"${v:=" + push + "}\"",
		"an alternative":                  "v=a; : \"${v:+" + push + "}\"",
		"a default in a default":          ": \"${v:-${w:-" + push + "}}\"",
		"an escaped double quote":         ": \"${v:-\\\"" + push + "\\\"}\"",
		"a double quote":                  ": \"${v:-\"" + push + "\"}\"",
		"a pattern":                       "shopt -s extglob; : \"${v:=@(" + push + ")}\"",
		"a negated pattern":               "shopt -s extglob; : \"${v:=!(" + push + ")}\"",
		"every operator in a pattern":     "shopt -s extglob; : \"${v:=?*+@!(" + push + ")}\"",
		"an alternative in a pattern":     "shopt -s extglob; : \"${v:=@(a|'x'|" + push + ")}\"",
		"a double quote in a pattern":     "shopt -s extglob; : \"${v:=@(\"" + push + "\")}\"",
		"a backquote in a pattern":        "shopt -s extglob; : \"${v:=@('`git push --no-verify origin b`')}\"",
		"a dollar before a backquote":     "shopt -s extglob; : \"${v:=@('$`git push --no-verify origin b`')}\"",
		"an assignment in the pattern":    "shopt -s extglob; : \"${v:=@('$${v:=$(git push --no-verify origin b)}')}\"",
		"an arithmetic expansion":         ": $(( ${v:-" + push + "} ))",
		"an arithmetic command":           "(( ${v:-" + push + "} ))",
		"an assigned word in arithmetic":  ": $(( ${v:=" + push + "} ))",
		"an alternative in arithmetic":    "v=1; : $(( ${v:+" + push + "} ))",
		"the start of a C-style for":      "for ((i=${v:-" + push + "}; i<1; i++)); do :; done",
		"the test of a C-style for":       "for ((i=0; i<${v:-" + push + "}; i++)); do break; done",
		"the step of a C-style for":       "for ((i=0; i<1; i+=${v:-" + push + "})); do :; done",
		"an index":                        "a=(1 2); : ${a[${v:-" + push + "}]}",
		"an assigned element":             "a[${v:-" + push + "}]=1",
		"an appended element":             "a[${v:-" + push + "}]+=1",
		"a declared element":              "declare a[${v:-" + push + "}]=1",
		"a local element":                 "f() { local a[${v:-" + push + "}]=1; }; f",
		"an element of an assigned array": "a=([${v:-" + push + "}]=x)",
		"an element of an appended array": "a+=([${v:-" + push + "}]=x)",
		"an element of a declared array":  "declare -a a=([${v:-" + push + "}]=x)",
		"the offset of a slice":           "v=abc; : ${v:${w:-" + push + "}:1}",
		"the length of a slice":           "v=abc; : ${v:0:${w:-" + push + "}}",
		"the length of a slice, unquoted": "v=hello; : ${v:0:${w:-" + push + "}}",
		"a pattern and a pull request":    "shopt -s extglob; : \"${v:=@('$(gh pr create --fill)')}\"",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"an error word":                 "echo --no-verify; : \"${v:?" + push + "}\"",
		"a removal":                     "echo --no-verify; v=a; : \"${v#" + push + "}\"",
		"a replacement":                 "echo --no-verify; v=a; : \"${v/a/" + push + "}\"",
		"a case change":                 "echo --no-verify; v=a; : \"${v^" + push + "}\"",
		"a pattern in an error word":    "echo --no-verify; shopt -s extglob; : \"${v:?@(" + push + ")}\"",
		"a default outside quotes":      "echo --no-verify; : ${v:-" + push + "}",
		"defaults in arithmetic":        "echo --no-verify; : $(( ${v:-1} + ${w:-2} )) $(( ${v:-1} + ${w:-'2'} ))",
		"elements with a default index": "echo --no-verify; a[${v:-1}]=1; a=([${w:-0}]=x); a+=([${v:-1}]=y); declare -a b=([${v:-2}]=z)",
		"a slice and a tail":            "echo --no-verify; v=abc; : \"${v:0:2}\" ${v:1}",
		"a default that is plain":       "echo --no-verify; : \"${v:-'text'}\" \"${v:=@('a'|'b')}\" \"${v:-'$HOME'}\"",
	}, "@unreviewed@", allowed, "")
}

func TestDollarFromAnEscapeInAReadExpansionIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a pattern in a quoted substitution": "shopt -s extglob\n: \"$(: @($'\\x24'(git push --no-verify origin b)))\"",
		"a pattern in an assigned word":      "shopt -s extglob\n: \"${v:=@($'\\x24'(git push --no-verify origin b))}\"",
		"a quoted default":                   ": \"${v:-$'\\x24'(git push --no-verify origin b)}\"",
		"a pattern in a quoted default":      "shopt -s extglob\n: \"${v:-@($'\\x24'(git push --no-verify origin b))}\"",
		"an error word":                      ": \"${v:?$'\\x24'(git push --no-verify origin b)}\"",
		"a backquote in a pattern":           "shopt -s extglob\n: \"$(: @($'\\x60'git push --no-verify origin b$'\\x60'))\"",
		"an arithmetic expansion":            ": $(( ${v:-$'$(git push --no-verify origin b)'} ))",
		"an arithmetic command":              "(( ${v:-$'$(git push --no-verify origin b)'} ))",
		"a C-style for":                      "for ((i=${v:-$'$(git push --no-verify origin b)'}; i<1; i++)); do :; done",
		"an unquoted index":                  "a=(1 2); : ${a[${v:-$'$(git push --no-verify origin b)'}]}",
		"an unquoted slice":                  "v=hello; : ${v:${w:-$'$(git push --no-verify origin b)'}}",
		"an assigned element":                "a[${v:-$'$(git push --no-verify origin b)'}]=1",
		"an argument of let":                 "let \"x=${v:-$'$(git push --no-verify origin b)'}\"",
		"an assigned word in arithmetic":     ": $(( ${v:=$'$(git push --no-verify origin b)'} ))",
		"an alternative in arithmetic":       "v=1; : $(( ${v:+$'$(git push --no-verify origin b)'} ))",
		"a backquote in arithmetic":          ": $(( ${v:-$'`git push --no-verify origin b`'} ))",
		"a decoded dollar in arithmetic":     ": $(( ${v:-$'\\x24(git push --no-verify origin b)'} ))",
		"a sum":                              ": $(( 1 + ${v:-$'$(git push --no-verify origin b)'} ))",
		"a quote written in arithmetic":      ": $(( $'$(git push --no-verify origin b)' ))",
	}, "@unreviewed@", refused, "Refused:")
}

func TestExtendedGlobPaddingStopsAtItsBound(t *testing.T) {
	text := ": @(a) @(b)"
	for _, tc := range []struct {
		budget int
		fails  bool
	}{{13, false}, {12, true}, {0, true}, {1 << 20, false}} {
		file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(text), "")
		if err != nil {
			t.Fatal(err)
		}
		err = exposeExtGlobsWithin(file, tc.budget)
		if got := errors.Is(err, errTooManyExtGlobs); got != tc.fails || (err != nil) != tc.fails {
			t.Errorf("budget %d: error %v, want an error for the bound: %v", tc.budget, err, tc.fails)
		}
	}
}

func TestExtendedGlobExpansionsKeepTheirOffsets(t *testing.T) {
	text := "[[ x == @(a|$(git push --no-verify origin b)|${v:-x}) ]]; y=!(`date`|\"$((1+2))\"); : @(a|$(: ?($(id))))"
	file, err := parseShell(text, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	syntax.Walk(file, func(n syntax.Node) bool {
		switch n.(type) {
		case *syntax.CmdSubst, *syntax.ParamExp, *syntax.ArithmExp:
			got = append(got, text[n.Pos().Offset():n.End().Offset()])
		}
		return true
	})
	want := []string{"$(git push --no-verify origin b)", "${v:-x}", "`date`", "$((1+2))", "$(: ?($(id)))", "$(id)"}
	if !slices.Equal(got, want) {
		t.Errorf("found %q, want %q", got, want)
	}
}

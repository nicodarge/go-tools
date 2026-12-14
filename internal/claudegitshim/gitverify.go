package claudegitshim

import "strings"

type argKind int

const (
	kindNone argKind = iota
	kindRequired
	kindOptional
)

// subSpec is the part of a subcommand's option table that reading --no-verify needs: which options take a
// value, so that a value is not read as an option, and which short option is the subcommand's -n.
type subSpec struct {
	long          map[string]argKind
	short         map[byte]argKind
	noVerifyShort byte
}

func options(none, required, optional string) map[string]argKind {
	out := map[string]argKind{}
	for kind, names := range map[argKind]string{kindNone: none, kindRequired: required, kindOptional: optional} {
		for _, name := range strings.Fields(names) {
			out[name] = kind
		}
	}
	return out
}

func shorts(none, required, optional string) map[byte]argKind {
	out := map[byte]argKind{}
	for kind, chars := range map[argKind]string{kindNone: none, kindRequired: required, kindOptional: optional} {
		for index := 0; index < len(chars); index++ {
			out[chars[index]] = kind
		}
	}
	return out
}

// gitSpecs are read from `git <subcommand> -h` and git-<subcommand>(1) of the git this shim was written
// against. -n is --no-verify only in commit and am; in push it is --dry-run, in merge and rebase
// --no-stat, in cherry-pick --no-commit. instaweb is here for the value of its --httpd, which it runs.
var gitSpecs = map[string]subSpec{
	"instaweb": {
		long:  options("local start stop restart", "httpd port browser modules", ""),
		short: shorts("l", "dpbm", ""),
	},
	"push": {
		long: options("verbose quiet all branches mirror delete tags dry-run porcelain force force-if-includes thin "+
			"set-upstream progress prune follow-tags atomic ipv4 ipv6 verify no-verify",
			"repo recurse-submodules receive-pack exec push-option", "force-with-lease signed"),
		short: shorts("vqdnfu46", "o", ""),
	},
	"commit": {
		long: options("quiet verbose reset-author signoff edit status all include interactive patch only dry-run short "+
			"branch ahead-behind porcelain long null amend no-post-rewrite post-rewrite allow-empty allow-empty-message "+
			"pathspec-file-nul verify no-verify",
			"file author date message reedit-message reuse-message fixup squash trailer template cleanup unified "+
				"inter-hunk-context pathspec-from-file", "gpg-sign untracked-files"),
		short:         shorts("qvseaiopzn", "FmcCtU", "Su"),
		noVerifyShort: 'n',
	},
	"merge": {
		long: options("stat summary compact-summary squash commit edit ff ff-only rerere-autoupdate verify-signatures verbose "+
			"quiet abort quit continue allow-unrelated-histories progress autostash overwrite-ignore signoff verify no-verify",
			"cleanup strategy strategy-option message file into-name", "log gpg-sign"),
		short: shorts("nevq", "sXmF", "S"),
	},
	"am": {
		long: options("interactive 3way quiet signoff utf8 keep keep-non-patch message-id keep-cr scissors "+
			"ignore-space-change ignore-whitespace reject continue resolved skip abort quit retry allow-empty "+
			"committer-date-is-author-date ignore-date rerere-autoupdate rebasing binary verify no-verify",
			"quoted-cr whitespace directory exclude include patch-format resolvemsg empty", "show-current-patch gpg-sign"),
		short:         shorts("inqsukmcr3", "Cp", "S"),
		noVerifyShort: 'n',
	},
	"rebase": {
		long: options("keep-base quiet verbose no-stat stat signoff committer-date-is-author-date reset-author-date "+
			"ignore-whitespace force-rebase no-ff ff continue skip abort quit edit-todo show-current-patch apply merge "+
			"interactive rerere-autoupdate autosquash update-refs autostash fork-point root reschedule-failed-exec "+
			"reapply-cherry-picks verify no-verify",
			"onto whitespace empty exec strategy strategy-option", "gpg-sign rebase-merges"),
		short: shorts("qvnfmi", "CsXx", "rS"),
	},
	"pull": {
		long: options("verbose quiet progress stat compact-summary squash commit edit ff ff-only verify-signatures autostash "+
			"allow-unrelated-histories all append force tags prune dry-run keep update-shallow unshallow ipv4 ipv6 "+
			"show-forced-updates set-upstream verify no-verify",
			"cleanup strategy strategy-option upload-pack depth shallow-since shallow-exclude deepen refmap server-option "+
				"negotiation-tip", "recurse-submodules rebase log signoff gpg-sign jobs"),
		short: shorts("vqnafptk46", "sXo", "rSj"),
	},
	"cherry-pick": {
		long: options("quit continue abort skip no-commit commit edit signoff rerere-autoupdate ff allow-empty "+
			"allow-empty-message keep-redundant-commits",
			"cleanup mainline strategy strategy-option empty", "gpg-sign"),
		short: shorts("nesx", "mX", "S"),
	},
}

// isNoVerifyAbbreviation is true for --no-verify and every prefix of it. In push, commit, merge, am and
// rebase a prefix is either --no-verify (when git finds it unique) or ambiguous, since every negatable
// option answers to --no-<its own prefix>, and git refuses an ambiguous one: reading every prefix as
// --no-verify refuses nothing git would run as something else, and needs no list of git's hidden options.
// cherry-pick has no --no-verify, so git refuses all of them there.
func isNoVerifyAbbreviation(name string) bool {
	return name != "" && strings.HasPrefix("no-verify", name)
}

// resolveLong is the kind of the option a long option name stands for, as parse-options matches it: the
// exact name, its negation, or the one option the name abbreviates. An ambiguous or unknown name takes no
// value.
func resolveLong(spec subSpec, name string) argKind {
	if kind, ok := spec.long[name]; ok {
		return kind
	}
	if rest, negated := strings.CutPrefix(name, "no-"); negated {
		if _, ok := spec.long[rest]; ok {
			return kindNone
		}
	}
	matches := map[string]argKind{}
	for option, kind := range spec.long {
		if strings.HasPrefix(option, name) {
			matches[option] = kind
		}
		if rest, negated := strings.CutPrefix(name, "no-"); negated && strings.HasPrefix(option, rest) {
			matches["no-"+option] = kindNone
		}
	}
	if len(matches) == 1 {
		for _, kind := range matches {
			return kind
		}
	}
	return kindNone
}

// skipsHooks reports whether the arguments after the subcommand leave the hooks out: --no-verify or one of
// its abbreviations, and -n where the subcommand has it as its short --no-verify. The last of that and
// an exact --verify wins, as in git. Arguments after -- are not options.
func skipsHooks(sub string, args []string) bool {
	spec, ok := gitSpecs[sub]
	if !ok {
		return false
	}
	skip := false
	index := 0
	for index < len(args) {
		arg := args[index]
		index++
		switch {
		case arg == "--":
			return skip
		case strings.HasPrefix(arg, "--"):
			name, _, glued := strings.Cut(arg[2:], "=")
			switch {
			case isNoVerifyAbbreviation(name):
				skip = true
			case !glued && (name == "verify" || name == "no-no-verify"):
				skip = false
			case !glued && resolveLong(spec, name) == kindRequired:
				index++
			}
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			cluster := arg[1:]
			for position := 0; position < len(cluster); position++ {
				char := cluster[position]
				if spec.noVerifyShort != 0 && char == spec.noVerifyShort {
					skip = true
				}
				kind := spec.short[char]
				if kind == kindOptional {
					break
				}
				if kind == kindRequired {
					if position == len(cluster)-1 {
						index++
					}
					break
				}
			}
		}
	}
	return skip
}

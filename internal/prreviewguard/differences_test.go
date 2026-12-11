package prreviewguard

// The corpus is the case list of the Python guard's test suite, with the exit code and message its
// cases expect. Each entry below is a case where this guard decides differently on purpose; the reason
// is the justification. Every other corpus case behaves exactly as the Python guard's suite expects.
func init() {
	const (
		parsedNotGuessed = "the parser reads `a[1<<X]=1` and `${x:1<<X}` as the arithmetic shift they are, so " +
			"the lines after them are separate commands and the call is judged where it runs"
		singleQuoted = "inside single quotes `$`, a backtick and `$(( ))` are plain characters, so the endpoint " +
			"is a literal path that is not the pulls endpoint"
		catIsData = "a bare cat prints its body, so a body that is not shell and holds the call on a line of its own is text; " +
			"the same body fed to a shell is refused"
		message = "refused as before, with the message of what the command does instead of the heredoc ambiguity: " +
			"the parser knows where the commands are"
		endsAtEOF = "refused as before, with the message of what the here-document holds: the parser ends a " +
			"here-document that is never closed at the end of the command, as bash does, so its text is read as a " +
			"script like a closed one instead of the command failing to parse"
	)
	for name, why := range map[string]string{
		"REFUSE shift in an array subscript, then a call":                                              parsedNotGuessed,
		"REFUSE shift in a parameter expansion, then a call":                                           parsedNotGuessed,
		"REFUSE gh api endpoint as the server reads it: a variable followed by a slash and a query":    singleQuoted,
		"REFUSE gh api endpoint as the server reads it: a variable followed by a fragment":             singleQuoted,
		"REFUSE gh api endpoint with a substitution: a slash inside backticks after a literal":         singleQuoted,
		"REFUSE gh api endpoint with a substitution: an arithmetic expansion with a slash after pulls": singleQuoted,
		"REFUSE gh api endpoint with a substitution: a repository variable removed by dot segments":    singleQuoted,
		"REFUSE gh api endpoint as the server reads it: an encoded variable": "`%24X` decodes to a literal `$X`, " +
			"which is a path segment, never an expansion",
		"REFUSE heredoc body with an apostrophe, then a call": catIsData,
	} {
		intentional[name] = difference{want: 0, why: why}
	}
	for name, substr := range map[string]string{
		"REFUSE a swallowed cd to the unreviewed clone, then a call":                  "no pr-reviewer verdict",
		"REFUSE a swallowed cd in a parameter expansion, then a call":                 "no pr-reviewer verdict",
		"REFUSE a here-string and a swallowed cd to the unreviewed clone":             "no pr-reviewer verdict",
		"REFUSE a swallowed GH_REPO, then a call":                                     "run it from the clone",
		"REFUSE a swallowed variable holding a push around the hooks":                 "cannot be read reliably",
		"REFUSE gh api head cannot be read: head in the query string from a variable": "does not exist",
	} {
		intentional[name] = difference{want: 2, substr: substr, why: message}
	}
	for _, name := range []string{
		"a here-document that is never closed makes the command unreadable, not a heredoc to compare: a push around the hooks",
		"a here-document that is never closed makes the command unreadable, not a heredoc to compare: a call",
	} {
		intentional[name] = difference{want: 2, substr: "holds a pull request or a push around the hooks", why: endsAtEOF}
	}
}

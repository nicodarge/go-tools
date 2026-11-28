package prreviewguard

// The corpus is the case list of the Python guard's test suite, with the exit code and message its
// cases expect. Each entry below is a case where this guard decides differently on purpose; the reason
// is the justification. Every other corpus case behaves exactly as the Python guard's suite expects.
func init() {
	const (
		heredocIsData = "a here-document body is data: its text is not a command, and a quoted delimiter " +
			"also keeps $( ) and backticks in it from running"
		parsedNotGuessed = "the parser reads `a[1<<X]=1` and `${x:1<<X}` as the arithmetic shift they are, so " +
			"the lines after them are separate commands and the call is judged where it runs"
		singleQuoted = "inside single quotes `$`, a backtick and `$(( ))` are plain characters, so the endpoint " +
			"is a literal path that is not the pulls endpoint"
		message = "refused as before, with the message of what the command does instead of the heredoc ambiguity: " +
			"the parser knows where the commands are"
	)
	for name, why := range map[string]string{
		"a heredoc body mentioning gh pr create is refused, not trusted":                               heredocIsData,
		"a heredoc body mentioning gh pr create is refused even from a reviewed clone":                 heredocIsData,
		"REFUSE quoted heredoc in a commit message, body names a call":                                 heredocIsData,
		"REFUSE quoted heredoc in a commit message, body names a push around the hooks":                heredocIsData,
		"REFUSE quoted here-document in a commit message, body in backticks and $( )":                  heredocIsData,
		"REFUSE quoted here-document, commit -F -, body in backticks and $( )":                         heredocIsData,
		"REFUSE double-quoted here-document delimiter, body in $( )":                                   heredocIsData,
		"REFUSE backslash-quoted here-document delimiter, body in $( )":                                heredocIsData,
		"REFUSE heredoc body with an apostrophe, then a call":                                          heredocIsData,
		"REFUSE quoted here-document, body in backticks":                                               heredocIsData,
		"REFUSE double-quoted here-document delimiter, body in backticks":                              heredocIsData,
		"REFUSE quoted here-document, backticks inside a line":                                         heredocIsData,
		"REFUSE a commit message heredoc that mentions push and has an apostrophe":                     heredocIsData,
		"REFUSE shift in an array subscript, then a call":                                              parsedNotGuessed,
		"REFUSE shift in a parameter expansion, then a call":                                           parsedNotGuessed,
		"REFUSE gh api endpoint as the server reads it: a variable followed by a slash and a query":    singleQuoted,
		"REFUSE gh api endpoint as the server reads it: a variable followed by a fragment":             singleQuoted,
		"REFUSE gh api endpoint with a substitution: a slash inside backticks after a literal":         singleQuoted,
		"REFUSE gh api endpoint with a substitution: an arithmetic expansion with a slash after pulls": singleQuoted,
		"REFUSE gh api endpoint with a substitution: a repository variable removed by dot segments":    singleQuoted,
		"REFUSE gh api endpoint as the server reads it: an encoded variable": "`%24X` decodes to a literal `$X`, " +
			"which is a path segment, never an expansion",
	} {
		intentional[name] = difference{want: 0, why: why}
	}
	for name, substr := range map[string]string{
		"a here-document that is never closed makes the command unreadable, not a heredoc to compare: a push around the hooks": "does not parse",
		"a here-document that is never closed makes the command unreadable, not a heredoc to compare: a call":                  "does not parse",
		"REFUSE a swallowed cd to the unreviewed clone, then a call":                                                           "no pr-reviewer verdict",
		"REFUSE a swallowed cd in a parameter expansion, then a call":                                                          "no pr-reviewer verdict",
		"REFUSE a here-string and a swallowed cd to the unreviewed clone":                                                      "no pr-reviewer verdict",
		"REFUSE a swallowed GH_REPO, then a call":                                                                              "run it from the clone",
		"REFUSE a swallowed variable holding a push around the hooks":                                                          "cannot be read reliably",
		"REFUSE gh api head cannot be read: head in the query string from a variable":                                          "does not exist",
	} {
		intentional[name] = difference{want: 2, substr: substr, why: message}
	}
}

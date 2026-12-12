package prreviewguard

import (
	"regexp"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// gitApplyOptions are the options of `git apply` that leave what it writes to the patch: it reads the patch
// from its standard input and writes the files the patch names, with the content the patch gives them.
var gitApplyOptions = setOf("-", "-v", "--verbose", "--binary", "--allow-empty", "--index", "-3", "--3way",
	"--ignore-space-change", "--ignore-whitespace")

var whitespaceActions = setOf("warn", "nowarn", "error", "error-all", "fix", "strip")

var hunkHeader = regexp.MustCompile(`^@@ -([0-9]+)(?:,([0-9]+))? \+[0-9]+(?:,([0-9]+))? @@`)

// patchedFile is a file a patch writes, by the name the patch gives it: created is true for a file it
// creates, whose content is then the lines it adds; any other file keeps what it held with the patch applied
// to it, which is not known. The lines are gathered in added and joined into text once the patch is read.
type patchedFile struct {
	name    string
	created bool
	text    string
	added   []string
}

// noteGitApply notes the files `git apply` writes: each file the patch names, by that name, with the lines
// it adds when the patch creates it, as written and with the blanks at the end of each line dropped, which git
// does under `--whitespace=fix`, `--whitespace=strip` and `apply.whitespace`, however they reach it. Git writes the names relative to its working directory, which the
// guard does not track here, so a file is noted by its base name and a run of a file of that name in any
// directory is read with its text. A patch that is not read (from a file, with an option that moves or
// reverses it, a binary one, one that renames, copies or links, or that does not parse) may write any file
// with any text.
func (k *walker) noteGitApply(args []string, s *syntax.Stmt, note func(path, text string, known bool)) {
	text, known := "", false
	if s != nil && plainGitApply(args) {
		text, known = k.stdinText(s)
	}
	if known && !hasDyn(text) {
		if files, ok := parsePatch(text); ok && len(files) > 0 {
			for _, file := range files {
				k.a.noteWrite(fileWrite{path: file.name, text: file.text, known: file.created, by: k.a.seq})
				lines := strings.Split(strings.TrimSuffix(file.text, "\n"), "\n")
				for index, line := range lines {
					lines[index] = strings.TrimRight(line, " \t\r")
				}
				if fixed := strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"; file.created && fixed != file.text {
					k.a.noteWrite(fileWrite{path: file.name, text: fixed, known: file.created, by: k.a.seq})
				}
			}
			return
		}
	}
	note(anyPath, "", false)
}

// plainGitApply is true for the arguments of a `git apply` that reads its patch from the standard input and
// has no option but the ones of gitApplyOptions (and --whitespace=<action>).
func plainGitApply(args []string) bool {
	for _, arg := range args {
		if action, ok := strings.CutPrefix(arg, "--whitespace="); ok {
			if !whitespaceActions[action] {
				return false
			}
			continue
		}
		if !gitApplyOptions[arg] {
			return false
		}
	}
	return true
}

// gitApplyArguments returns the arguments after apply of a `git apply` call, and whether no option of git
// stands before the subcommand. Behind such an option (-C, --git-dir, --work-tree) the call is still a git
// apply, which writes files, and where is not read.
func gitApplyArguments(words []string) (args []string, plain, ok bool) {
	if len(words) < 2 || baseName(words[0]) != "git" {
		return nil, false, false
	}
	for index := 1; index < len(words); index++ {
		switch word := words[index]; {
		case word == "apply":
			return words[index+1:], index == 1, true
		case word == "-C" || word == "-c" || word == "--config-env" || gitValueOptions[word] || isRedirectFlag(word):
			index++
		case strings.HasPrefix(word, "-"):
		default:
			return nil, false, false
		}
	}
	return nil, false, false
}

// parsePatch reads the files a unified diff writes: a file it creates (`--- /dev/null`) has the lines its
// hunks add, a file it changes is not known. The hunks are read by their line counts, as git reads them, so a
// removed line that starts with `-- ` is not a header. A patch that holds a binary section, a rename, a copy,
// a mode that makes a link, a quoted file name, a name with white space, a hunk that does not add up or a
// `-0,0` hunk of a file it does not create (git creates the file) is not read.
func parsePatch(text string) ([]patchedFile, bool) {
	lines := strings.Split(text, "\n")
	var files []patchedFile
	current := -1
	for index := 0; index < len(lines); {
		line := lines[index]
		switch {
		case strings.HasPrefix(line, "GIT binary patch"), strings.HasPrefix(line, "Binary files "),
			strings.HasPrefix(line, "rename "), strings.HasPrefix(line, "copy "),
			strings.HasPrefix(line, "similarity index"), strings.HasPrefix(line, "dissimilarity index"),
			strings.HasPrefix(line, "new file mode 12"), strings.HasPrefix(line, "new mode 12"):
			return nil, false
		case strings.HasPrefix(line, "--- ") && index+1 < len(lines) && strings.HasPrefix(lines[index+1], "+++ "):
			from, to := patchName(line[4:]), patchName(lines[index+1][4:])
			if strings.HasPrefix(from, "\"") || strings.HasPrefix(to, "\"") || strings.ContainsAny(from, " \t\r\v\f") || strings.ContainsAny(to, " \t\r\v\f") {
				return nil, false
			}
			current = -1
			if to != "/dev/null" {
				name := baseName(strings.TrimSuffix(to, "/"))
				if name == "" || name == "." || name == ".." {
					return nil, false
				}
				files = append(files, patchedFile{name: name, created: from == "/dev/null"})
				current = len(files) - 1
			}
			index += 2
		case strings.HasPrefix(line, "@@ "):
			match := hunkHeader.FindStringSubmatch(line)
			if match == nil || current < 0 {
				return nil, false
			}
			oldCount, newCount, ok := hunkCounts(match[2:])
			if !ok {
				return nil, false
			}
			if oldCount == 0 && match[2] != "" && strings.Trim(match[1], "0") == "" && !files[current].created {
				return nil, false
			}
			index++
			for oldCount > 0 || newCount > 0 {
				if index >= len(lines) {
					return nil, false
				}
				body := lines[index]
				index++
				switch {
				case body == "" || body[0] == ' ':
					oldCount--
					newCount--
				case body[0] == '-':
					oldCount--
				case body[0] == '+':
					newCount--
					if files[current].created {
						files[current].added = append(files[current].added, body[1:])
					}
				case body[0] == '\\':
				default:
					return nil, false
				}
				if oldCount < 0 || newCount < 0 {
					return nil, false
				}
			}
			for index < len(lines) && strings.HasPrefix(lines[index], "\\") {
				index++
			}
		default:
			index++
		}
	}
	for index := range files {
		if len(files[index].added) > 0 {
			files[index].text = strings.Join(files[index].added, "\n") + "\n"
		}
	}
	return files, true
}

// hunkCounts are the number of old and new lines of a hunk, which is one when the header names none.
func hunkCounts(match []string) (oldCount, newCount int, ok bool) {
	counts := [2]int{1, 1}
	for position, text := range match {
		if text == "" {
			continue
		}
		n, err := strconv.Atoi(text)
		if err != nil || n > 1<<20 {
			return 0, 0, false
		}
		counts[position] = n
	}
	return counts[0], counts[1], true
}

// patchName is the file name of a `---` or `+++` line: the name up to a tab, which starts the time stamp.
// Git also ends a name at a space or a carriage return, which parsePatch does not read.
func patchName(text string) string {
	name, _, _ := strings.Cut(text, "\t")
	return strings.TrimSpace(name)
}

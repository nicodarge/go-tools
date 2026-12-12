package prreviewguard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nicodarge/go-tools/internal/reviewverdict"
)

type stopFixture struct {
	*fixture
}

type stopCase struct {
	name       string
	work       string
	message    any
	agent      *string
	entrypoint *string
	pathOnly   string
	wantLines  int
	wantLast   []string
	substr     string
	payloadCwd string
	extra      map[string]any
}

func (sf *stopFixture) verdictLines(work string) [][]string {
	common := sf.git(work, "rev-parse", "--path-format=absolute", "--git-common-dir")
	return reviewverdict.Checker{}.Verdicts(filepath.Join(common, "pr-review-verdict"))
}

func nonEmpty(lines [][]string) [][]string {
	var out [][]string
	for _, line := range lines {
		if len(line) > 0 {
			out = append(out, line)
		}
	}
	return out
}

func (sf *stopFixture) report(sha, verdict string, base, clone string, sections ...string) string {
	if len(sections) == 0 {
		sections = []string{"Nits"}
	}
	body := []string{"## PR Review — branch feat", "", "Reviewed at feat (" + sha + "), merge base " + base + ".", ""}
	for _, section := range sections {
		body = append(body, "### "+section, "- [f:1] something.", "")
	}
	where := ""
	if clone != "" {
		where = " in " + clone
	}
	body = append(body, "### Verdict", verdict+". Reviewed "+sha+" against merge base "+base+where+".")
	return strings.Join(body, "\n")
}

func (sf *stopFixture) stop(c stopCase) {
	sf.t.Helper()
	before := len(nonEmpty(sf.verdictLines(c.work)))
	agent, entrypoint := "pr-reviewer", cli()
	if c.agent != nil {
		agent = *c.agent
	}
	if c.entrypoint != nil {
		entrypoint = c.entrypoint
	}
	cwd := c.payloadCwd
	if cwd == "" {
		cwd = c.work
	}
	payload := map[string]any{"hook_event_name": "SubagentStop", "agent_type": agent, "agent_id": "a1", "cwd": cwd,
		"last_assistant_message": c.message}
	for key, value := range c.extra {
		payload[key] = value
	}
	data, err := json.Marshal(payload)
	if err != nil {
		sf.t.Fatal(err)
	}
	code, stderr, stdout := sf.run(string(data), invocation{entrypoint: entrypoint, withRecord: true, pathOnly: c.pathOnly, procCwd: c.work})
	lines := nonEmpty(sf.verdictLines(c.work))
	if code != 0 {
		sf.t.Errorf("%s: exit %d, a SubagentStop hook must never block (%s)", c.name, code, stderr)
	}
	if got := len(lines) - before; got != c.wantLines {
		sf.t.Errorf("%s: %d line(s) recorded, want %d (%s)", c.name, got, c.wantLines, stdout)
	}
	if c.wantLast != nil && (len(lines) == 0 || len(lines[len(lines)-1]) < 3 || lines[len(lines)-1][1] != c.wantLast[0] || lines[len(lines)-1][2] != c.wantLast[1]) {
		sf.t.Errorf("%s: last verdict line %v, want %v", c.name, lines[len(lines)-1:], c.wantLast)
	}
	if c.substr != "" && !strings.Contains(stdout, c.substr) {
		sf.t.Errorf("%s: stdout %q lacks %q", c.name, strings.TrimSpace(stdout), c.substr)
	}
}

func TestSubagentStop(t *testing.T) {
	fx := newFixture(t)
	sf := &stopFixture{fixture: fx}
	rec := fx.build("rec")
	tip := fx.git(rec, "rev-parse", "HEAD")
	base := fx.git(rec, "merge-base", "HEAD", "origin/production")
	first := fx.git(rec, "rev-parse", "HEAD~1")
	elsewhere := filepath.Join(fx.tmp, "plain_dir")
	if err := os.Mkdir(elsewhere, 0o750); err != nil {
		t.Fatal(err)
	}
	r := func(sha, verdict string, sections ...string) string {
		return sf.report(sha, verdict, base, "", sections...)
	}

	sf.stop(stopCase{name: "nits only, ready to merge", work: rec, message: r(tip, "ready to merge"), wantLines: 1, wantLast: []string{tip, "clean"}, substr: "recorded"})
	if code, stderr, _ := fx.run(bashPayload("gh pr create --fill", rec), invocation{entrypoint: cli(), procCwd: rec}); code != 0 {
		t.Errorf("a recorded clean verdict opens the gate: exit %d (%s)", code, stderr)
	}
	sf.stop(stopCase{name: "Critical finding", work: rec, message: r(tip, "needs changes", "Critical", "Nits"), wantLines: 1, wantLast: []string{tip, "needs-changes"}})
	if code, stderr, _ := fx.run(bashPayload("gh pr create --fill", rec), invocation{entrypoint: cli(), procCwd: rec}); code != 2 || !strings.Contains(stderr, "needs-changes") {
		t.Errorf("a recorded needs-changes verdict closes it: exit %d (%s)", code, stderr)
	}
	sf.stop(stopCase{name: "Important finding", work: rec, message: r(tip, "needs changes", "Important"), wantLines: 1, wantLast: []string{tip, "needs-changes"}})
	sf.stop(stopCase{name: "Critical finding but the verdict says ready", work: rec, message: r(tip, "ready to merge", "Critical"), wantLines: 1, wantLast: []string{tip, "needs-changes"}})
	sf.stop(stopCase{name: "needs discussion", work: rec, message: r(tip, "needs discussion"), wantLines: 1, wantLast: []string{tip, "needs-changes"}})
	sf.stop(stopCase{name: "short sha and short merge base", work: rec, message: sf.report(tip[:8], "ready to merge", base[:8], ""), wantLines: 1, wantLast: []string{tip, "clean"}})
	sf.stop(stopCase{name: "upper-case sha", work: rec, message: r(strings.ToUpper(tip), "ready to merge"), wantLines: 1, wantLast: []string{tip, "clean"}})
	sf.stop(stopCase{name: "an older commit than the checked-out tip records nothing", work: rec, message: r(first, "ready to merge"), substr: "not the tip"})
	for label, verdict := range map[string]string{"Not ready to merge": "Not ready to merge", "not ready to merge": "This is not ready to merge", "not ready, no merge phrase": "Not ready yet"} {
		sf.stop(stopCase{name: "negated verdict: " + label, work: rec, message: r(tip, verdict), wantLines: 1, wantLast: []string{tip, "needs-changes"}})
	}
	for label, verdict := range map[string]string{
		"contraction": "I can't call it ready to merge", "isn't": "It isn't ready to merge",
		"cannot": "The change cannot be called ready to merge", "never": "Never ready to merge in this state",
		"typographic apostrophe": "It isn’t ready to merge", "conditional": "Would be ready to merge if the fix lands",
		"future": "Will be ready to merge after changes", "hardly": "Hardly ready to merge",
		"far from": "Far from ready to merge", "prefixed": "nope, ready to merge",
	} {
		sf.stop(stopCase{name: "verdict that only mentions ready to merge records nothing: " + label, work: rec, message: r(tip, verdict), substr: "says neither"})
	}
	for label, verdict := range map[string]string{"capitalised with a full stop": "Ready to merge", "bare": "ready to merge", "exclamation": "READY TO MERGE!", "spaced": "  Ready   to  merge "} {
		sf.stop(stopCase{name: "verdict that is just ready to merge: " + label, work: rec, message: r(tip, verdict), wantLines: 1, wantLast: []string{tip, "clean"}})
	}
	sf.stop(stopCase{name: "verdict with nothing but the clause", work: rec,
		message:   "### Verdict\nReady to merge.\nReviewed " + tip + " against merge base " + base + ".",
		wantLines: 1, wantLast: []string{tip, "clean"}})
	sf.stop(stopCase{name: "text after ready to merge", work: rec,
		message: "### Verdict\nReady to merge, but check f:1 first.\nReviewed " + tip + " against merge base -.", substr: "says neither"})
	sf.stop(stopCase{name: "a path containing 'not' does not negate the verdict", work: rec, message: sf.report(tip, "ready to merge", base, rec),
		wantLines: 1, wantLast: []string{tip, "clean"}})
	verdictTail := "\n### Verdict\nready to merge. Reviewed " + tip + " against merge base " + base + "."
	sf.stop(stopCase{name: "Critical and Important sections that say None", work: rec,
		message:   "## PR Review\n\n### Critical (must fix before merge)\nNone.\n\n### Important (should fix)\n- None\n\n### Nits\n- [f:1] x.\n" + verdictTail,
		wantLines: 1, wantLast: []string{tip, "clean"}})
	sf.stop(stopCase{name: "Critical section that says None and then a finding", work: rec,
		message:   "## PR Review\n\n### Critical (must fix)\nNone. Except a real bug in f:1.\n" + verdictTail,
		wantLines: 1, wantLast: []string{tip, "needs-changes"}})
	for label, findings := range map[string]string{
		"bold Critical": "**Critical**\n- [f:1] a real bug.\n", "bold Critical with the body on the line": "**Critical** a real bug in f:1.\n",
		"bold Critical: colon inside": "**Critical:** a real bug in f:1.\n", "bold Important": "**Important**: a real bug in f:1.\n",
		"bullet Important": "- **Important** a real bug in f:1.\n", "Critical colon": "Critical: a real bug in f:1.\n",
		"Important colon, upper case": "IMPORTANT: a real bug in f:1.\n", "Critical None, then Important": "**Critical** None.\n**Important**\n- a real bug.\n",
		"ATX heading in bold": "### **Critical**\n- [f:1] a real bug.\n", "level-1 heading": "# Critical\n- [f:1] a real bug.\n",
		"level-5 heading": "##### Critical\n- [f:1] a real bug.\n", "parenthetical and colon": "Critical (must fix before merge):\n- [f:1] a real bug.\n",
		"parenthetical alone": "Critical (must fix before merge)\n- [f:1] a real bug.\n", "setext heading": "Critical\n---\n- [f:1] a real bug.\n",
		"setext heading with equals signs": "Important\n=====\n- [f:1] a real bug.\n", "numbered": "1. Critical: a real bug in f:1.\n",
		"underscores": "__Critical__\n- [f:1] a real bug.\n", "brackets": "[Critical] a real bug in f:1.\n",
		"emoji heading": "### \U0001f534 Critical\n- [f:1] a real bug.\n", "HTML tag": "<b>Critical</b>\n- [f:1] a real bug.\n",
		"indented heading": "  ### Critical\n- [f:1] a real bug.\n", "heading, None, then a bold finding": "### Critical\nNone.\n**Note:** a real bug in f:1.\n",
		"heading after a None section":                           "### Important\nNone.\n\n### Critical\n- [f:1] a real bug.\n",
		"None with an exception, then a plain Nits label":        "Critical:\nNone, except f:1.\n\nNits:\n- x.\n",
		"None, then a line starting with Nits that is a finding": "Critical:\nNone.\nNits in f:1 are fatal: a real bug.\n",
		"a finding above a Pre-PR steps section":                 "### Critical\n- [f:1] a real bug.\n\n### Pre-PR steps\n- Run the noop.\n",
		"a Pre-PR steps item that opens with Important":          "### Pre-PR steps\n- Important: f:1 is a real bug.\n",
	} {
		sf.stop(stopCase{name: "finding line above the Verdict: " + label, work: rec, message: "## PR Review\n\n" + findings + verdictTail,
			wantLines: 1, wantLast: []string{tip, "needs-changes"}})
	}
	for label, findings := range map[string]string{
		"bold None": "**Critical** None.\n**Important** None.\n", "colon None": "Critical: None\nImportant: none.\n",
		"bold None on its own line": "**Critical**\nNone.\n\n**Nits**\n- [f:1] x.\n", "italic None": "**Critical**\n_None_\n\n**Important**\n*None.*\n",
		"italic None with a period outside": "Critical:\n_None_.\n", "None followed by a plain Nits label": "Critical:\nNone.\n\nNits:\n- [f:1] x.\n",
		"None followed by a plain Questions label": "Important:\nNone.\n\nQuestions:\n- [f:1] x?\n", "heading": "### Critical\nNone.\n",
		"setext heading": "Critical\n---\nNone.\n\nImportant\n---\nNone.\n", "emoji heading": "### \U0001f534 Critical\nNone\n\n### Nits\n- [f:1] x.\n",
		"HTML tag": "<b>Critical</b>\nNone.\n", "Pre-PR steps heading after a None section": "### Critical\nNone.\n\n### Pre-PR steps\n- Run the noop.\n",
		"plain Pre-PR steps label after a None section": "Critical:\nNone.\n\nPre-PR steps:\n- Run the noop.\n",
		"Pre-PR steps alone":                            "### Pre-PR steps\n- Run the noop of the pushed tip on a node.\n",
	} {
		sf.stop(stopCase{name: "finding line that says None: " + label, work: rec, message: "## PR Review\n\n" + findings + verdictTail,
			wantLines: 1, wantLast: []string{tip, "clean"}})
	}
	sf.stop(stopCase{name: "a path and a caveat after ready to merge record nothing", work: rec,
		message: "### Verdict\nready to merge. Reviewed " + tip + " against merge base " + strings.Repeat("b", 40) + " in " + rec + ". Caveat: x", substr: "says neither"})
	sf.stop(stopCase{name: "a Reviewed clause quoted above the Verdict is not the clause", work: rec,
		message: "Quote: Reviewed " + tip + " against merge base " + strings.Repeat("b", 40) + ".\n### Verdict\nready to merge.", substr: "no 'Reviewed"})

	feat2 := fx.build("feat2_checked_out")
	feat2Reviewed := fx.git(feat2, "rev-parse", "HEAD")
	fx.git(feat2, "checkout", "-qb", "other")
	fx.commit(feat2, "three")
	feat2Base := fx.git(feat2, "merge-base", "HEAD", "origin/production")
	f2 := func(sha string) string { return sf.report(sha, "ready to merge", feat2Base, "") }
	sf.stop(stopCase{name: "the reviewed sha is not on the checked-out branch", work: feat2, message: f2(feat2Reviewed), substr: "not the tip of other"})
	sf.stop(stopCase{name: "the sha is a commit of the clone but not the tip", work: feat2, message: f2(fx.git(feat2, "rev-parse", "HEAD~1")), substr: "not the tip"})
	feat2Tip := fx.git(feat2, "rev-parse", "HEAD")
	sf.stop(stopCase{name: "the sha is the tip of the checked-out branch", work: feat2, message: f2(feat2Tip), wantLines: 1, wantLast: []string{feat2Tip, "clean"}})

	sf.stop(stopCase{name: "a merge base that is another commit records nothing", work: rec, message: sf.report(tip, "ready to merge", tip, ""), substr: "merge base"})
	sf.stop(stopCase{name: "a merge base that is no commit of the clone records nothing", work: rec, message: sf.report(tip, "ready to merge", strings.Repeat("c", 40), ""), substr: "merge base"})
	sf.stop(stopCase{name: "no merge base named while the clone has one records nothing", work: rec, message: sf.report(tip, "ready to merge", "-", ""), substr: "merge base"})
	sf.stop(stopCase{name: "a needs-changes verdict with a wrong merge base records nothing either", work: rec,
		message: sf.report(tip, "needs changes", strings.Repeat("c", 40), "", "Critical"), substr: "merge base"})
	sf.stop(stopCase{name: "an upper-case merge base is the same commit", work: rec, message: sf.report(tip, "ready to merge", strings.ToUpper(base), ""), wantLines: 1, wantLast: []string{tip, "clean"}})
	sf.stop(stopCase{name: "a 7-character merge base is a prefix of the computed one", work: rec, message: sf.report(tip, "ready to merge", base[:7], ""), wantLines: 1, wantLast: []string{tip, "clean"}})
	sf.stop(stopCase{name: "a merge base that only shares its first characters with the computed one", work: rec,
		message: sf.report(tip, "ready to merge", base[:7]+strings.Repeat("0", 33), ""), substr: "merge base"})
	noRemote := fx.build("no_remote_base")
	fx.git(noRemote, "update-ref", "-d", "refs/remotes/origin/production")
	noRemoteTip := fx.git(noRemote, "rev-parse", "HEAD")
	sf.stop(stopCase{name: "no remote default branch and no merge base named", work: noRemote, message: sf.report(noRemoteTip, "ready to merge", "-", ""), wantLines: 1, wantLast: []string{noRemoteTip, "clean"}})
	sf.stop(stopCase{name: "no remote default branch but a merge base named", work: noRemote, message: sf.report(noRemoteTip, "ready to merge", base, ""), substr: "not computable"})
	headBase := fx.build("head_base")
	headTip := fx.git(headBase, "rev-parse", "HEAD")
	headTrunkBase := fx.git(headBase, "rev-parse", "HEAD~1")
	fx.git(headBase, "update-ref", "refs/remotes/origin/trunk", headTip)
	fx.git(headBase, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	sf.stop(stopCase{name: "origin/HEAD decides the default branch: the production merge base is wrong", work: headBase,
		message: sf.report(headTip, "ready to merge", headTrunkBase, ""), substr: "origin/trunk"})
	sf.stop(stopCase{name: "origin/HEAD decides the default branch: its merge base is right", work: headBase,
		message: sf.report(headTip, "ready to merge", headTip, ""), wantLines: 1, wantLast: []string{headTip, "clean"}})

	sessionCwd := fx.build("session_cwd")
	sf.stop(stopCase{name: "clone named in the clause, session cwd elsewhere", work: rec, message: sf.report(tip, "ready to merge", base, rec),
		payloadCwd: elsewhere, wantLines: 1, wantLast: []string{tip, "clean"}})
	if len(nonEmpty(sf.verdictLines(sessionCwd))) != 0 {
		t.Error("clone named in the clause: the session cwd's clone was recorded into as well")
	}
	for label, wrapped := range map[string]string{"backticks": "`" + rec + "`", "parentheses": "(" + rec + ")", "quotes": `"` + rec + `"`, "brackets and a comma": "[" + rec + "],"} {
		sf.stop(stopCase{name: "clone path wrapped in " + label, work: rec, message: sf.report(tip, "ready to merge", base, wrapped),
			payloadCwd: elsewhere, wantLines: 1, wantLast: []string{tip, "clean"}})
	}
	sf.stop(stopCase{name: "clone path in another work tree than the reviewer's cwd", work: rec, message: sf.report(tip, "ready to merge", base, rec),
		payloadCwd: sessionCwd, substr: "ran in the work tree"})
	if err := os.Mkdir(filepath.Join(rec, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	sf.stop(stopCase{name: "reviewer cwd in a subdirectory of the named clone", work: rec, message: sf.report(tip, "ready to merge", base, rec),
		payloadCwd: filepath.Join(rec, "sub"), wantLines: 1, wantLast: []string{tip, "clean"}})
	sf.stop(stopCase{name: "relative clone path", work: rec, message: sf.report(tip, "ready to merge", base, "rec"), substr: "not absolute"})
	sf.stop(stopCase{name: "clone path that is no directory", work: rec, message: sf.report(tip, "ready to merge", base, fx.tmp+"/nowhere"), substr: "not a directory"})
	sf.stop(stopCase{name: "clone path that is no git work tree", work: rec, message: sf.report(tip, "ready to merge", base, elsewhere), substr: "not a git work tree"})
	sf.stop(stopCase{name: "clone path is a bare repository", work: rec, message: sf.report(tip, "ready to merge", base, fx.tmp+"/rec.git")})

	report := r(tip, "ready to merge")
	writeTranscript := func(name string, entries ...any) string {
		var sb strings.Builder
		for _, entry := range entries {
			data, err := json.Marshal(entry)
			if err != nil {
				t.Fatal(err)
			}
			sb.Write(data)
			sb.WriteString("\n")
		}
		path := filepath.Join(fx.tmp, name)
		fx.writeFile(path, sb.String())
		return path
	}
	assistant := func(blocks ...map[string]any) map[string]any {
		return map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": blocks}}
	}
	handback := writeTranscript("handback.jsonl",
		map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "review"}},
		assistant(map[string]any{"type": "thinking", "thinking": ""}),
		assistant(map[string]any{"type": "tool_use", "id": "t1", "name": "SubagentHandback", "input": map[string]any{"message": report}}),
		map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "content": "ok"}}}})
	sf.stop(stopCase{name: "report in a hand-back tool call, empty last message", work: rec, message: "", extra: map[string]any{"agent_transcript_path": handback}, wantLines: 1, wantLast: []string{tip, "clean"}})
	sf.stop(stopCase{name: "report in a hand-back tool call, last message is prose", work: rec, message: "Done.", extra: map[string]any{"agent_transcript_path": handback}, wantLines: 1, wantLast: []string{tip, "clean"}})
	texts := writeTranscript("text.jsonl",
		assistant(map[string]any{"type": "text", "text": "intro"}),
		assistant(map[string]any{"type": "text", "text": r(tip, "needs changes", "Critical")}))
	sf.stop(stopCase{name: "report in the last assistant text", work: rec, message: "", extra: map[string]any{"agent_transcript_path": texts}, wantLines: 1, wantLast: []string{tip, "needs-changes"}})
	lower := writeTranscript("lower.jsonl", assistant(map[string]any{"type": "tool_use", "id": "t1", "name": "mcp__x__handback", "input": map[string]any{"message": report}}))
	sf.stop(stopCase{name: "hand-back name matched in any case", work: rec, message: "", extra: map[string]any{"agent_transcript_path": lower}, wantLines: 1, wantLast: []string{tip, "clean"}})
	sf.stop(stopCase{name: "transcript is not absolute", work: rec, message: "", extra: map[string]any{"agent_transcript_path": "handback.jsonl"}})
	sf.stop(stopCase{name: "transcript is missing", work: rec, message: "", extra: map[string]any{"agent_transcript_path": fx.tmp + "/missing.jsonl"}})
	sf.stop(stopCase{name: "transcript holds no report", work: rec, message: "", extra: map[string]any{
		"agent_transcript_path": writeTranscript("none.jsonl", assistant(map[string]any{"type": "text", "text": "hello"}))}})
	big := []any{assistant(map[string]any{"type": "tool_use", "id": "t1", "name": "SubagentHandback", "input": map[string]any{"message": report}}),
		assistant(map[string]any{"type": "text", "text": strings.Repeat("x", 4000)})}
	for range 1200 {
		big = append(big, assistant(map[string]any{"type": "text", "text": strings.Repeat("y", 4000)}))
	}
	sf.stop(stopCase{name: "report older than the transcript read cap is not found", work: rec, message: "", extra: map[string]any{"agent_transcript_path": writeTranscript("big.jsonl", big...)}})
	sf.stop(stopCase{name: "sha that is no commit here", work: rec, message: sf.report(strings.Repeat("a", 40), "ready to merge", base, ""), substr: "not a commit"})
	sf.stop(stopCase{name: "no Reviewed line", work: rec, message: "### Verdict\nready to merge.", substr: "not recorded"})
	sf.stop(stopCase{name: "no Verdict section", work: rec, message: "Reviewed " + tip + " against merge base " + strings.Repeat("b", 40) + ".\n### Nits\n- x"})
	sf.stop(stopCase{name: "verdict in no known words", work: rec, message: r(tip, "looks fine to me")})
	other, empty, sdk := "verifier", "", "sdk-cli"
	sf.stop(stopCase{name: "another agent", work: rec, message: report, agent: &other})
	sf.stop(stopCase{name: "no agent type", work: rec, message: report, agent: &empty})
	sf.stop(stopCase{name: "unattended entrypoint", work: rec, message: report, entrypoint: &sdk})
	gitOnly := filepath.Join(fx.tmp, "git_only")
	if err := os.MkdirAll(gitOnly, 0o750); err != nil {
		t.Fatal(err)
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(gitPath, filepath.Join(gitOnly, "git")); err != nil {
		t.Fatal(err)
	}
	sf.stop(stopCase{name: "pr-review-record not installed", work: rec, message: report, pathOnly: gitOnly, substr: "not installed"})
	sf.stop(stopCase{name: "message is not a string", work: rec, message: []string{"Reviewed"}})
	detached := fx.build("detached_rec")
	fx.git(detached, "checkout", "-q", "--detach")
	detachedTip := fx.git(detached, "rev-parse", "HEAD")
	sf.stop(stopCase{name: "detached HEAD, record fails, the hook still exits 0", work: detached,
		message: sf.report(detachedTip, "ready to merge", fx.git(detached, "merge-base", "HEAD", "origin/production"), ""), substr: "is on a detached HEAD"})

	raw := func(text string) {
		t.Helper()
		if code, stderr, _ := fx.run(text, invocation{entrypoint: cli(), withRecord: true}); code != 0 {
			t.Errorf("malformed SubagentStop %q: exit %d, want 0 (%s)", text, code, stderr)
		}
	}
	raw(`{"hook_event_name": "SubagentStop", "agent_type": "pr-reviewer"}`)
	for _, extra := range []string{`"cwd": 5`, `"agent_type": ["x"]`, `"last_assistant_message": {"a": 1}`,
		`"agent_transcript_path": 7, "last_assistant_message": ""`, `"cwd": null, "last_assistant_message": null, "agent_type": null`} {
		raw(`{"hook_event_name": "SubagentStop", "agent_type": "pr-reviewer", "cwd": "` + rec + `", "last_assistant_message": "x", ` + extra + `}`)
	}
	raw("{\"hook_event_name\": \"SubagentStop\", \"agent_type\": \"pr-reviewer\", \"last_assistant_message\": \"\xff\xfe\x80 ready\"}")
	raw("{\"hook_event_name\": \"SubagentStop\", \"agent_type\": \"pr-rev\xff")
	raw(`{"hook_event_name": "SubagentStop", "agent_type": "pr-rev`)
	raw(`{"hook_event_name": "SubagentStop"`)
}

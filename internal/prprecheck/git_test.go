package prprecheck

import (
	"reflect"
	"strings"
	"testing"
)

func TestParsePatch(t *testing.T) {
	patch := strings.Join([]string{
		"diff --git a/a.go b/a.go",
		"index 111..222 100644",
		"--- a/a.go",
		"+++ b/a.go",
		"@@ -3,2 +3,1 @@ func x() {",
		"--- not a header",
		"-old two",
		"+new three",
		`\ No newline at end of file`,
		"@@ -10,0 +10,2 @@",
		"+added ten",
		"+added eleven",
		"diff --git a/gone.sh b/gone.sh",
		"deleted file mode 100644",
		"--- a/gone.sh",
		"+++ /dev/null",
		"@@ -1,2 +0,0 @@",
		"-one",
		"-two",
		"diff --git a/img.png b/img.png",
		"Binary files a/img.png and b/img.png differ",
		"diff --git \"a/sp ace\\t.txt\" \"b/sp ace\\t.txt\"",
		"--- \"a/sp ace\\t.txt\"",
		"+++ \"b/sp ace\\t.txt\"",
		"@@ -1 +1 @@",
		"-x",
		"+y",
		"",
	}, "\n")
	// The first hunk removes two lines (3 and 4) and adds one.
	want := []fileChange{
		{
			Path:    "a.go",
			Removed: []changedLine{{3, "-- not a header"}, {4, "old two"}},
			Added:   []changedLine{{3, "new three"}, {10, "added ten"}, {11, "added eleven"}},
		},
		{Path: "gone.sh", Removed: []changedLine{{1, "one"}, {2, "two"}}},
		{Path: "sp ace\t.txt", Removed: []changedLine{{1, "x"}}, Added: []changedLine{{1, "y"}}},
	}
	got := parsePatch(patch)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parsePatch:\n got %+v\nwant %+v", got, want)
	}
}

func TestParsePatchDropsLinesOverTheLimit(t *testing.T) {
	patch := "--- a/x\n+++ b/x\n@@ -1 +1 @@\n-" + strings.Repeat("a", maxLineLen+1) + "\n+short\n"
	got := parsePatch(patch)
	if len(got) != 1 || len(got[0].Removed) != 0 || len(got[0].Added) != 1 {
		t.Fatalf("parsePatch = %+v", got)
	}
}

func TestResolveRefusesOptionsAndUnknownRevisions(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "a\n")
	r.commit("one")
	for _, rev := range []string{"", "--output=x", "-h", "nope", "HEAD:a.txt"} {
		if _, err := r.g.resolve(t.Context(), rev); err == nil {
			t.Errorf("resolve(%q) succeeded", rev)
		}
	}
	if _, err := r.g.resolve(t.Context(), "HEAD"); err != nil {
		t.Errorf("resolve(HEAD): %v", err)
	}
}

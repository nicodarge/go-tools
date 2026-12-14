package gitargs

import "testing"

func TestIsMailCommandFlag(t *testing.T) {
	for arg, want := range map[string]bool{
		"--to-cmd":          true,
		"--to-cmd=x":        true,
		"-to-cmd":           true,
		"--TO-CMD":          true,
		"--cc-cmd=x":        true,
		"--header-cmd":      true,
		"--sendmail-cmd":    true,
		"--smtp-server=x":   true,
		"--smtp":            true,
		"--to-c":            true,
		"--se":              true,
		"--to":              false,
		"--cc":              false,
		"--to=x":            false,
		"-t":                false,
		"--s":               false,
		"--quiet":           false,
		"to-cmd":            false,
		"":                  false,
		"--":                false,
		"--no-to-cmd":       false,
		"--subject=to-cmd":  false,
		"--smtp-server-opt": false,
	} {
		if got := IsMailCommandFlag(arg); got != want {
			t.Errorf("IsMailCommandFlag(%q) = %v, want %v", arg, got, want)
		}
	}
}

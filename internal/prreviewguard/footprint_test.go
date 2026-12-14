package prreviewguard

import (
	"reflect"
	"testing"

	"mvdan.cc/sh/v3/syntax"
)

// inFootprint are the fields of the analysis that footprint() reads: a walk changes them and a walk reads them.
var inFootprint = []string{
	"funcs", "aliases", "aliasAt", "known", "namerefs", "homeNamed", "configPairs",
	"shadowNames", "traps", "trapSeen", "writes", "links", "runs", "generation", "uses", "writeKeys", "runKeys",
	"globText", "oneWord", "subscripted", "subscriptBytes", "judged", "touched", "discards",
	"aliasUnread", "aliasDead", "aliasOff", "trapMentioned", "trapUnread", "physical", "cdLost", "configExpanded",
	"usesOverflow", "writesOverflow", "runsOverflow", "touchedAny", "rerunning", "inTrap", "discardPending",
	"hiddenReason",
}

// outOfFootprint are the fields that are not, each with the one word that says why: static (set before the
// walk starts), cache (a result kept for the next lookup), scoped (set and restored around a nested read),
// transient (read back only inside the statement or loop that wrote it), markers (the placeholders of words
// built at run time), output (what the walk returns) and counter (a bound on the work).
var outOfFootprint = map[string]string{
	"dyn": "markers", "ansi": "markers", "ansiCut": "markers", "braced": "markers", "globRunes": "markers",
	"vanishing": "markers",
	"entries":   "output", "keys": "cache",
	"expanding": "scoped", "prCreateMentioned": "scoped", "inFunc": "scoped", "ghRepoLocal": "scoped", "origin": "scoped", "depth": "scoped",
	"prose": "scoped", "dataBody": "scoped", "storedBody": "scoped", "visiting": "scoped",
	"leaves": "transient", "quotedWord": "transient",
	"seq": "counter", "steps": "counter",
	"wholeKnown": "cache", "wholeCall": "cache", "reachedNames": "cache", "sites": "cache", "parents": "cache",
	"census": "cache", "parsed": "cache", "relevant": "cache",
	"file": "static", "deadline": "static", "pushMentioned": "static", "topStmt": "static", "unit": "static",
	"readonlyMention": "static", "wholeMention": "static", "scriptsOpens": "static", "scriptsBypass": "static",
	"collectOnly": "static", "bypassMentioned": "static", "expandsMentioned": "static", "counters": "static",
	"openingMentioned": "static", "ghRepoMentioned": "static", "callMentioned": "static", "homeWriteText": "static",
	"homeBare": "static", "textRule": "static", "command": "static", "arithmeticText": "static", "trapText": "static",
	"integerMentioned": "static", "ourMentioned": "static", "cdpath": "static", "home": "static", "shadowed": "static",
	"shadowedNames": "static", "constVars": "static", "evaluator": "static", "prompted": "static",
	"nullglob": "static",
}

// Every field of the analysis is either in the footprint or out of it with a reason, so a field added to the
// analysis cannot be left out of the footprint by not having been looked at.
func TestEveryAnalysisFieldIsClassified(t *testing.T) {
	typ := reflect.TypeOf(analysis{})
	fields := map[string]bool{}
	for index := range typ.NumField() {
		fields[typ.Field(index).Name] = true
	}
	seen := map[string]bool{}
	for _, name := range inFootprint {
		switch {
		case seen[name]:
			t.Errorf("%s is listed twice in inFootprint", name)
		case !fields[name]:
			t.Errorf("inFootprint lists %s, which is not a field of analysis", name)
		}
		seen[name] = true
		if reason, out := outOfFootprint[name]; out {
			t.Errorf("%s is in the footprint and also out of it (%s)", name, reason)
		}
	}
	for name, reason := range outOfFootprint {
		if !fields[name] {
			t.Errorf("outOfFootprint lists %s, which is not a field of analysis", name)
		}
		if reason == "" {
			t.Errorf("%s is out of the footprint with no reason", name)
		}
	}
	for name := range fields {
		if !seen[name] && outOfFootprint[name] == "" {
			t.Errorf("analysis.%s is in neither inFootprint nor outOfFootprint: classify it, and add it to footprint() if a walk changes it and a walk reads it", name)
		}
	}
}

// changes makes, for each field in the footprint, the one change a walk could make to it: a first entry in a
// table or a list, a larger count, a flag set, a text set.
var changes = map[string]func(a *analysis){
	"funcs":          func(a *analysis) { a.funcs = map[string][]funcDef{"f": {{body: &syntax.Stmt{}}}} },
	"aliases":        func(a *analysis) { a.aliases = map[string]string{"a": "b"} },
	"aliasAt":        func(a *analysis) { a.aliasAt = map[string]int{"a": 1} },
	"known":          func(a *analysis) { a.known = map[string]string{"x": "1"} },
	"namerefs":       func(a *analysis) { a.namerefs = map[string]bool{"r": true} },
	"homeNamed":      func(a *analysis) { a.homeNamed = map[string]bool{"r": true} },
	"configPairs":    func(a *analysis) { a.configPairs = map[string]*configPair{"p": {keys: []string{"k"}}} },
	"shadowNames":    func(a *analysis) { a.shadowNames = map[string]bool{"f": true} },
	"traps":          func(a *analysis) { a.traps = []trapDef{{action: "x"}} },
	"trapSeen":       func(a *analysis) { a.trapSeen = map[string]bool{"x": true} },
	"writes":         func(a *analysis) { a.writes = []fileWrite{{path: "p"}} },
	"links":          func(a *analysis) { a.links = []fileLink{{}} },
	"runs":           func(a *analysis) { a.runs = []*scriptRun{{}} },
	"generation":     func(a *analysis) { a.generation++ },
	"uses":           func(a *analysis) { a.uses = []cmdUse{{name: "n"}} },
	"writeKeys":      func(a *analysis) { a.writeKeys = map[string]bool{"k": true} },
	"runKeys":        func(a *analysis) { a.runKeys = map[string]bool{"k": true} },
	"globText":       func(a *analysis) { a.globText = map[string]bool{"k": true} },
	"oneWord":        func(a *analysis) { a.oneWord = map[string]bool{"k": true} },
	"subscripted":    func(a *analysis) { a.subscripted = map[subscriptKey]bool{{text: "t"}: true} },
	"subscriptBytes": func(a *analysis) { a.subscriptBytes++ },
	"judged":         func(a *analysis) { a.judged = map[string]bool{"k": true} },
	"touched":        func(a *analysis) { a.touched = []touchedFile{{paths: []string{"/x"}}} },
	"discards":       func(a *analysis) { a.discards = []state{{}} },
	"aliasUnread":    func(a *analysis) { a.aliasUnread = true },
	"aliasDead":      func(a *analysis) { a.aliasDead = true },
	"aliasOff":       func(a *analysis) { a.aliasOff = true },
	"trapMentioned":  func(a *analysis) { a.trapMentioned = true },
	"trapUnread":     func(a *analysis) { a.trapUnread = true },
	"physical":       func(a *analysis) { a.physical = true },
	"cdLost":         func(a *analysis) { a.cdLost = true },
	"configExpanded": func(a *analysis) { a.configExpanded = true },
	"usesOverflow":   func(a *analysis) { a.usesOverflow = true },
	"writesOverflow": func(a *analysis) { a.writesOverflow = true },
	"runsOverflow":   func(a *analysis) { a.runsOverflow = true },
	"touchedAny":     func(a *analysis) { a.touchedAny = true },
	"rerunning":      func(a *analysis) { a.rerunning = true },
	"inTrap":         func(a *analysis) { a.inTrap = true },
	"discardPending": func(a *analysis) { a.discardPending = &state{} },
	"hiddenReason":   func(a *analysis) { a.hiddenReason = "x" },
}

// A change to any field in the footprint changes the footprint, and every slot of it is moved by some field,
// so a slot no field fills (a literal that grew shorter than its array) fails here.
func TestFootprintChangesWithEachFieldItCovers(t *testing.T) {
	var base analysis
	start := base.footprint()
	if start != base.footprint() {
		t.Fatal("the footprint of an analysis that did not change differs from itself")
	}
	hashes, sizes, flags := map[int]bool{}, map[int]bool{}, map[int]bool{}
	for _, name := range inFootprint {
		change, ok := changes[name]
		if !ok {
			t.Errorf("no change is made to %s", name)
			continue
		}
		var a analysis
		change(&a)
		got := a.footprint()
		if got == start {
			t.Errorf("a change to %s leaves the footprint as it was", name)
		}
		for index := range got.hashes {
			hashes[index] = hashes[index] || got.hashes[index] != start.hashes[index]
		}
		for index := range got.sizes {
			sizes[index] = sizes[index] || got.sizes[index] != start.sizes[index]
		}
		for index := range got.flags {
			flags[index] = flags[index] || got.flags[index] != start.flags[index]
		}
	}
	if len(changes) != len(inFootprint) {
		t.Errorf("%d changes for %d fields in the footprint", len(changes), len(inFootprint))
	}
	for index := range start.hashes {
		if !hashes[index] {
			t.Errorf("no field moves hashes[%d]", index)
		}
	}
	for index := range start.sizes {
		if !sizes[index] {
			t.Errorf("no field moves sizes[%d]", index)
		}
	}
	for index := range start.flags {
		if !flags[index] {
			t.Errorf("no field moves flags[%d]", index)
		}
	}
}

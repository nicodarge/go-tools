package prreviewguard

import (
	"fmt"
	"strconv"
	"strings"
)

// A loop body is walked twice, the second time from the state the first left and with what the first noted:
// a function, an alias or a variable defined late in the body is called by a command early in it in the
// next iteration. A loop inside a loop is walked twice per walk of the loop around it, so nesting n loops
// walks the innermost body 2^n times. The second walk reads what the first walk wrote: when the body wrote
// nothing a walk reads and the state it started from is the state it ends in, the second walk would repeat
// the first one exactly, and is skipped. What a body writes is its footprint on the analysis: the fields
// that a walk changes and a walk reads. A field a walk changes and no walk reads is not in it (the calls
// to judge, the caches, the markers of words built at run time, the counters of the limits), and neither
// is a field that is only set before the walk starts. TestEveryAnalysisFieldIsClassified lists each field of
// the analysis as in the footprint or out of it, so a new field has to be placed in one.

const (
	fnvOffset = 14695981039346656037
	fnvPrime  = 1099511628211
)

// mix folds the parts into the hash h.
func mix(h uint64, parts ...string) uint64 {
	for _, part := range parts {
		for index := range len(part) {
			h ^= uint64(part[index])
			h *= fnvPrime
		}
		h ^= 0xff
		h *= fnvPrime
	}
	return h
}

// footprint is a summary of the walk-visible parts of the analysis: a sum of per-entry hashes for each table
// whose entries a walk may replace, the size of each table it only grows, and the flags it only sets. Two
// summaries are equal when the analysis has not changed between them.
type footprint struct {
	hashes [7]uint64
	sizes  [17]int
	flags  [15]bool
	hidden string
}

func (a *analysis) footprint() footprint {
	var f footprint
	for name, defs := range a.funcs {
		for index, def := range defs {
			f.hashes[0] += mix(fnvOffset, name, strconv.Itoa(index), fmt.Sprintf("%p", def.body), strconv.FormatBool(def.maybe))
		}
	}
	for name, text := range a.aliases {
		f.hashes[1] += mix(fnvOffset, name, text)
	}
	for name, at := range a.aliasAt {
		f.hashes[2] += mix(fnvOffset, name, strconv.Itoa(at))
	}
	for name, value := range a.known {
		f.hashes[3] += mix(fnvOffset, name, value)
	}
	for name, set := range a.namerefs {
		f.hashes[4] += mix(fnvOffset, name, strconv.FormatBool(set))
	}
	for name, set := range a.homeNamed {
		f.hashes[5] += mix(fnvOffset, name, strconv.FormatBool(set))
	}
	for name, pair := range a.configPairs {
		if pair != nil {
			f.hashes[6] += mix(fnvOffset, name, strings.Join(pair.keys, "\x00"), "\x01", strings.Join(pair.values, "\x00"))
		}
	}
	// [...] makes the compiler refuse a list that is not as long as the array it fills
	f.sizes = [...]int{len(a.shadowNames), len(a.traps), len(a.trapSeen), len(a.writes), len(a.links), len(a.runs),
		a.generation, len(a.uses), len(a.writeKeys), len(a.runKeys), len(a.globText), len(a.oneWord), len(a.subscripted),
		a.subscriptBytes, len(a.judged), len(a.touched), len(a.discards)}
	f.flags = [...]bool{a.aliasUnread, a.aliasDead, a.aliasOff, a.trapMentioned, a.trapUnread, a.physical, a.cdLost,
		a.configExpanded, a.usesOverflow, a.writesOverflow, a.runsOverflow, a.touchedAny, a.rerunning, a.inTrap,
		a.discardPending != nil}
	f.hidden = a.hiddenReason
	return f
}

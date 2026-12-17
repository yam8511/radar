package nativeui

import (
	"regexp"
	"slices"
	"strings"
)

// A verdict's sentence as text (web/src/components/diagnose/verdictText.ts).

var (
	verdictCode     = regexp.MustCompile("`[^`\n]+`")
	verdictLink     = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	verdictEmphasis = regexp.MustCompile(`(^|\W)[*_](\S(?:[^*_\n]*\S)?)[*_](\W|$)`)
)

type verdictPart struct {
	code bool
	text string
}

// verdictParts splits a sentence into prose and literal code; what is inside
// a code span is never read as markdown.
func verdictParts(s string) []verdictPart {
	var out []verdictPart
	prose := func(s string) {
		s = verdictLink.ReplaceAllString(s, "$1")
		s = strings.ReplaceAll(s, "**", "")
		// Two emphases with one space between share it, so one pass misses the second.
		for range 2 {
			s = verdictEmphasis.ReplaceAllString(s, "$1$2$3")
		}
		if s != "" {
			out = append(out, verdictPart{text: s})
		}
	}
	at := 0
	for _, m := range verdictCode.FindAllStringIndex(s, -1) {
		prose(s[at:m[0]])
		out = append(out, verdictPart{code: true, text: s[m[0]+1 : m[1]-1]})
		at = m[1]
	}
	prose(s[at:])
	return out
}

func plainVerdict(s string) string {
	var b strings.Builder
	for _, part := range verdictParts(s) {
		b.WriteString(part.text)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func sortedByStart(runs []AIRun) []AIRun {
	out := slices.Clone(runs)
	slices.SortStableFunc(out, func(a, b AIRun) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out
}

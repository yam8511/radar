package nativeui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

var bkNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// bkCase is an object, what its badge says, what its cells say, and text its
// overview must and (with a leading "!") must not have.
type bkCase struct {
	name, key, obj, status string
	tone                   Tone
	cells                  map[string]string
	shows                  []string
}

func bkParse(s string) map[string]any {
	var obj map[string]any
	if err := json.Unmarshal([]byte(s), &obj); err != nil {
		panic(err)
	}
	return obj
}

func bkRun(t *testing.T, cases []bkCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			view, ok := kindViews[tc.key]
			if !ok {
				t.Fatalf("%s is not registered", tc.key)
			}
			obj := bkParse(tc.obj)
			if view.status != nil {
				if text, tone := view.status(obj); text != tc.status || tone != tc.tone {
					t.Errorf("status = %q %v, want %q %v", text, tone, tc.status, tc.tone)
				}
			}
			r := Row{cells: map[string]listCell{}}
			if view.cells != nil {
				view.cells(obj, &r, bkNow)
			}
			for col, want := range tc.cells {
				if got := r.cells[col].text; got != want {
					t.Errorf("%s = %q, want %q", col, got, want)
				}
			}
			if len(tc.shows) == 0 {
				return
			}
			sections := genericSections(obj)
			if view.sections != nil {
				sections = view.sections(obj, bkNow)
			}
			text := bkText(sections...)
			for _, want := range tc.shows {
				want, absent := strings.CutPrefix(want, "!")
				if strings.Contains(text, want) == absent {
					t.Errorf("overview has %q: %v\n%s", want, !absent, text)
				}
			}
		})
	}
}

func bkText(sections ...Section) string {
	var b strings.Builder
	for _, s := range sections {
		fmt.Fprintf(&b, "# %s\n%s\n%s\n", s.Title, s.Note, strings.Join(append(s.Lines, s.Tags...), "\n"))
		if s.Alert != nil {
			fmt.Fprintf(&b, "alert %v %s: %s %v\n", s.Alert.Tone, s.Alert.Title, s.Alert.Text, s.Alert.Items)
		}
		for _, f := range s.Fields {
			fmt.Fprintf(&b, "%s: %s\n", f.Label, f.Value)
		}
		for _, c := range s.Cards {
			fmt.Fprintf(&b, "* %s [%s] %s %v %v %v %s\n", c.Title, c.Badge, c.Sub, c.Fields, c.Tags, c.Lines, c.Code)
		}
		if s.Grid != nil {
			for i, row := range s.Grid.Rows {
				tone := ToneNeutral
				if i < len(s.Grid.Tones) {
					tone = s.Grid.Tones[i]
				}
				fmt.Fprintf(&b, "| %s | %v\n", strings.Join(row, " | "), tone)
			}
		}
		for _, n := range s.Nested {
			fmt.Fprintf(&b, "%s: %v\n", n.Name, n.Value)
		}
	}
	return b.String()
}

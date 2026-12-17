package nativeui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

var netNow = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// netCase is an object of one kind and what its row and page must say. shows
// and hides are looked for in the text of the whole page.
type netCase struct {
	name, key, obj string
	status         string
	tone           Tone
	cells          map[string]string
	shows, hides   []string
}

func netObj(t *testing.T, text string) map[string]any {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal([]byte(text), &obj); err != nil {
		t.Fatalf("%v in %s", err, text)
	}
	return obj
}

func runNetCases(t *testing.T, cases []netCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			obj := netObj(t, c.obj)
			v, ok := kindViews[c.key]
			if !ok {
				t.Fatalf("%s is not registered", c.key)
			}
			if c.status != "" {
				if text, tone := v.status(obj); text != c.status || tone != c.tone {
					t.Errorf("status = %q %v, want %q %v", text, tone, c.status, c.tone)
				}
			}
			if len(c.cells) > 0 {
				r := Row{cells: map[string]listCell{}}
				v.cells(obj, &r, netNow)
				for col, want := range c.cells {
					if got := r.cells[col].text; got != want {
						t.Errorf("%s = %q, want %q", col, got, want)
					}
				}
			}
			if len(c.shows)+len(c.hides) == 0 {
				return
			}
			page := netPage(v.sections(obj, netNow))
			for _, want := range c.shows {
				if !strings.Contains(page, want) {
					t.Errorf("page lacks %q:\n%s", want, page)
				}
			}
			for _, not := range c.hides {
				if strings.Contains(page, not) {
					t.Errorf("page shows %q:\n%s", not, page)
				}
			}
		})
	}
}

func netPage(sections []Section) string {
	var b strings.Builder
	fields := func(fs []Field) {
		for _, f := range fs {
			fmt.Fprintf(&b, "%s=%s", f.Label, f.Value)
			if f.Ref != nil {
				fmt.Fprintf(&b, " -> %s.%s %s/%s", f.Ref.Kind, f.Ref.Group, f.Ref.Namespace, f.Ref.Name)
			}
			b.WriteString("\n")
		}
	}
	for _, s := range sections {
		fmt.Fprintf(&b, "# %s %s\n", s.Title, s.Note)
		if s.Alert != nil {
			fmt.Fprintf(&b, "! %s: %s %v\n", s.Alert.Title, s.Alert.Text, s.Alert.Items)
		}
		fields(s.Fields)
		fmt.Fprintln(&b, s.Tags, s.Lines, s.Code)
		if s.Grid != nil {
			fmt.Fprintln(&b, s.Grid.Columns, s.Grid.Rows)
		}
		for _, c := range s.Cards {
			fmt.Fprintf(&b, "- %s [%s] %s %v %v %s\n", c.Title, c.Badge, c.Sub, c.Tags, c.Lines, c.Code)
			fields(c.Fields)
		}
	}
	return b.String()
}

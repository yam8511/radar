package nativeui

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"
)

// The Home cards' drawings (web/src/components/drawings): each is a list of
// parts on a 96×96 grid whose class says what the part is. The light theme
// prints them in two inks, a tint out of register under an outline; the dark
// one cuts them from paper.

//go:embed home-drawings.txt
var homeDrawingsFile string

var homeDrawings = func() map[string]string {
	out := map[string]string{}
	for line := range strings.Lines(homeDrawingsFile) {
		if name, body, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			out[name] = body
		}
	}
	return out
}()

// homeTone is a card's state; it colors the drawing's toned parts, the status
// and the border.
type homeTone int

const (
	toneOK homeTone = iota
	toneInfo
	toneWarn
	toneAlert
	toneCrit
	toneQuiet
)

func (t homeTone) drawn(dark bool) uint32 {
	switch t {
	case toneOK:
		return 0x22C55E
	case toneInfo:
		return 0x3B82F6
	case toneWarn:
		return 0xF59E0B
	case toneAlert:
		return 0xF97316
	case toneCrit:
		return 0xEF4444
	}
	return cond[uint32](dark, 0xB0B5C0, 0x6B7080)
}

// mixHex is the color t of the way from a to b.
func mixHex(a, b uint32, t float64) string {
	var out uint32
	for shift := 16; shift >= 0; shift -= 8 {
		x, y := float64(a>>shift&0xFF), float64(b>>shift&0xFF)
		out |= uint32(x+(y-x)*t+0.5) << shift
	}
	return fmt.Sprintf("#%06X", out)
}

var drawingClass = regexp.MustCompile(`class="([^"]*)"`)

func paperPart(class string, tone uint32) string {
	stroke := func(color string, width string) string {
		return `fill="none" stroke="` + color + `" stroke-width="` + width + `"`
	}
	switch class {
	case "b":
		return `fill="#7EACDC"`
	case "b2":
		return `fill="#A8C7E8"`
	case "hole":
		return `fill="` + mixHex(0x2D4E82, 0x0B1020, 0.3) + `"`
	case "sym":
		return `fill="` + mixHex(0x2D4E82, 0x0B1020, 0.3) + `" font-size="21" font-weight="700"`
	case "dt":
		return stroke(mixHex(0x3B66A8, 0, 0.15), "1.4")
	case "dt dash":
		return stroke("#5088CC", "2")
	case "shk arm":
		return stroke("#5088CC", "4")
	case "shk", "shk hands":
		return stroke("#5088CC", "6")
	case "led":
		return `fill="#F4F7FC"`
	case "k":
		return `fill="` + mixHex(tone, 0xFFFFFF, 0.2) + `"`
	case "k2":
		return `fill="` + mixHex(tone, 0, 0.08) + `"`
	case "kd karc", "kd legs":
		return stroke(mixHex(tone, 0, 0.15), "4")
	}
	return stroke(mixHex(tone, 0, 0.4), "1.5")
}

func tintPart(class string, tone uint32) string {
	switch class {
	case "b", "b2":
		return `fill="#5088CC" fill-opacity="0.38"`
	case "shk", "shk arm", "shk hands":
		return `fill="none" stroke="#5088CC" stroke-opacity="0.38" stroke-width="6"`
	case "k", "k2":
		return `fill="` + mixHex(tone, 0, 0) + `" fill-opacity="0.85"`
	case "kd karc", "kd legs":
		return `fill="none" stroke="` + mixHex(tone, 0, 0) + `" stroke-width="5"`
	}
	return `display="none"`
}

func inkPart(class string) string {
	switch class {
	case "led":
		return `fill="#1A1C20"`
	case "sym":
		return `fill="#1A1C20" font-size="21" font-weight="700"`
	}
	return `fill="none" stroke="#1A1C20" stroke-width="1.7"`
}

func drawingSVG(name string, tone homeTone, dark bool) string {
	body := homeDrawings[name]
	paint := func(part func(string) string) string {
		return drawingClass.ReplaceAllStringFunc(body, func(m string) string {
			return part(drawingClass.FindStringSubmatch(m)[1])
		})
	}
	c := tone.drawn(dark)
	inner := ""
	if dark {
		inner = paint(func(s string) string { return paperPart(s, c) })
	} else {
		inner = `<g transform="translate(3 2.4)">` + paint(func(s string) string { return tintPart(s, c) }) + `</g><g>` + paint(inkPart) + `</g>`
	}
	return `<svg xmlns="http://www.w3.org/2000/svg" width="96" height="96" viewBox="0 0 96 96">` + inner + `</svg>`
}

type drawingKey struct {
	name string
	tone homeTone
	dark bool
}

var drawingCache = map[drawingKey]*ui.SVG{}

func (a *App) drawing(c *ui.Context, name string, tone homeTone, size float32) {
	k := drawingKey{name, tone, a.shell.dark}
	svg := drawingCache[k]
	if svg == nil {
		svg = ui.MustParseSVG([]byte(drawingSVG(name, tone, k.dark)))
		drawingCache[k] = svg
	}
	ui.Image(c, svg).Size(size, size).Shrink(0)
}

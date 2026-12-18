package nativeui

import (
	_ "embed"
	"log"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// The web UI's typefaces (packages/k8s-ui/src/theme), embedded so the window
// reads the same on every machine.
var (
	//go:embed fonts/DMSans.ttf
	dmSans []byte
	//go:embed fonts/DMMono-Regular.ttf
	dmMonoRegular []byte
	//go:embed fonts/DMMono-Medium.ttf
	dmMonoMedium []byte
)

const (
	fontSans = "DM Sans"
	fontMono = "DM Mono"
)

// palette is the web UI's theme variables (packages/k8s-ui/src/theme/
// variables.css), by role, for one of its two modes. Lobe UI's tokens carry
// most of them; the ones it has no name for (the rail, the well, hover and
// active fills) are read from here.
type palette struct {
	Sidebar, Base, Surface, Raised, Well, Elevated, Hover, Active ui.Color

	Text, Text2, Text3, TextDisabled ui.Color

	Border, BorderLight, BorderSubtle ui.Color

	Accent, AccentLight, AccentMuted, AccentText ui.Color
	Selection, SelectionStrong, SelectionBorder  ui.Color

	Success, Warning, Error, Info, Alert ui.Color
}

var (
	brand600 = ui.RGB(0x4A, 0x7C, 0xC9)
	brand400 = ui.RGB(0x6A, 0x9F, 0xE0)
	brand500 = ui.RGB(0x50, 0x88, 0xCC)

	lightPalette = palette{
		Sidebar:  ui.RGB(0xE7, 0xEC, 0xF5),
		Base:     ui.RGB(0xF0, 0xF3, 0xF9),
		Surface:  ui.RGB(0xF8, 0xFB, 0xFE),
		Raised:   ui.RGB(0xFF, 0xFF, 0xFF),
		Well:     ui.RGB(0xF1, 0xF4, 0xF9),
		Elevated: ui.RGB(0xEB, 0xEF, 0xF6),
		Hover:    ui.RGB(0xE1, 0xE7, 0xF2),
		Active:   ui.RGB(0xD3, 0xDC, 0xEC),

		Text:         ui.RGB(0x1A, 0x1C, 0x20),
		Text2:        ui.RGB(0x55, 0x58, 0x60),
		Text3:        ui.RGB(0x6B, 0x70, 0x80),
		TextDisabled: ui.RGB(0xA0, 0xA4, 0xAC),

		Border:       ui.RGB(0xD8, 0xE0, 0xEE),
		BorderLight:  ui.RGB(0xCD, 0xD6, 0xE8),
		BorderSubtle: ui.RGBA(74, 100, 180, 0.07),

		Accent:          brand600,
		AccentLight:     ui.RGB(0x3B, 0x66, 0xA8),
		AccentMuted:     brand600.Alpha(0.12),
		AccentText:      ui.RGB(0x3B, 0x66, 0xA8),
		Selection:       brand600.Alpha(0.10),
		SelectionStrong: brand600.Alpha(0.20),
		SelectionBorder: brand600.Alpha(0.30),
	}
	darkPalette = palette{
		Sidebar:  ui.RGB(0x05, 0x0B, 0x14),
		Base:     ui.RGB(0x05, 0x0B, 0x14),
		Surface:  ui.RGB(0x0E, 0x1A, 0x2C),
		Raised:   ui.RGB(0x17, 0x25, 0x3D),
		Well:     ui.RGB(0x0A, 0x16, 0x26),
		Elevated: ui.RGB(0x14, 0x22, 0x38),
		Hover:    ui.RGB(0x1F, 0x2F, 0x4A),
		// color-mix(in srgb, #283B59 94%, brand-500)
		Active: ui.RGB(0x2A, 0x40, 0x60),

		Text:         ui.RGB(0xF5, 0xF6, 0xF8),
		Text2:        ui.RGB(0xD8, 0xDA, 0xE0),
		Text3:        ui.RGB(0xB0, 0xB5, 0xC0),
		TextDisabled: ui.RGB(0x6A, 0x70, 0x80),

		Border:       ui.RGB(0x22, 0x30, 0x4A),
		BorderLight:  ui.RGB(0x2A, 0x38, 0x53),
		BorderSubtle: ui.RGBA(255, 255, 255, 0.04),

		Accent:          brand400,
		AccentLight:     ui.RGB(0x8B, 0xB5, 0xEA),
		AccentMuted:     brand400.Alpha(0.18),
		AccentText:      ui.RGB(0x8B, 0xB5, 0xEA),
		Selection:       brand400.Alpha(0.15),
		SelectionStrong: brand400.Alpha(0.25),
		SelectionBorder: brand400.Alpha(0.30),
	}
)

func init() {
	for _, p := range []*palette{&lightPalette, &darkPalette} {
		p.Success = ui.RGB(0x22, 0xC5, 0x5E)
		p.Warning = ui.RGB(0xF5, 0x9E, 0x0B)
		p.Error = ui.RGB(0xEF, 0x44, 0x44)
		p.Info = ui.RGB(0x3B, 0x82, 0xF6)
		p.Alert = ui.RGB(0xF9, 0x73, 0x16)
	}
}

// radarTokens is Lobe UI's tokens for mode with the web UI's colors, radii
// and sizes in their places.
func radarTokens(base *theme.Tokens, p palette) theme.Tokens {
	t := *base
	t.BgLayout, t.BgContainer, t.BgElevated = p.Base, p.Surface, p.Raised
	t.BgBase, t.BgContainerSecondary = p.Surface, p.Well
	t.BgSpotlight = p.Raised
	t.Fill, t.FillSecondary, t.FillTertiary, t.FillQuaternary = p.Active, p.Hover, p.Elevated, p.Well
	t.FillAlter, t.FillContent, t.FillContentHover = p.Well, p.Elevated, p.Hover
	t.BgTextHover, t.BgTextActive = p.Hover, p.Active
	t.Border, t.BorderSecondary, t.Split = p.Border, p.Border, p.Border
	t.BorderBg = p.Surface

	t.Text, t.TextBase, t.TextHeading = p.Text, p.Text, p.Text
	t.TextSecondary, t.TextLabel = p.Text2, p.Text2
	t.TextTertiary, t.TextDescription, t.TextPlaceholder = p.Text3, p.Text3, p.Text3
	t.TextQuaternary, t.TextDisabled = p.TextDisabled, p.TextDisabled
	t.Icon, t.IconHover = p.Text3, p.Text2

	t.Primary, t.PrimaryHover, t.PrimaryActive = p.Accent, p.AccentLight, p.AccentLight
	t.PrimaryBg, t.PrimaryBgHover = p.AccentMuted, p.SelectionStrong
	t.PrimaryBorder, t.PrimaryBorderHover = p.SelectionBorder, p.Accent
	t.PrimaryText, t.PrimaryTextHover, t.PrimaryTextActive = p.AccentText, p.AccentText, p.AccentText
	t.PrimaryFill, t.PrimaryFillSecondary, t.PrimaryFillTertiary, t.PrimaryFillQuaternary =
		p.SelectionStrong, p.Selection, p.AccentMuted, p.Selection
	t.Link, t.LinkHover, t.LinkActive = p.Accent, p.AccentLight, p.AccentLight

	t.Success, t.Warning, t.Error, t.Info = p.Success, p.Warning, p.Error, p.Info

	// Tailwind's scale as the web UI rounds it: 6px badges, 8px inputs, 10px
	// buttons, 14px cards and dialogs.
	t.BorderRadiusXS, t.BorderRadiusSM, t.BorderRadius, t.BorderRadiusLG = 4, 6, 8, 14
	t.FontSize, t.FontSizeSM, t.FontSizeLG, t.FontSizeXL = 14, 12, 16, 20
	return t
}

var (
	radarThemeOnce sync.Once
	radarTheme     *theme.Config
)

// radarConfig is the window's theme: the web UI's, in its fonts.
func radarConfig() *theme.Config {
	radarThemeOnce.Do(func() {
		for _, f := range []struct {
			data   []byte
			family string
		}{{dmSans, fontSans}, {dmMonoRegular, fontMono}, {dmMonoMedium, fontMono}} {
			if err := ui.RegisterFont(f.data, f.family); err != nil {
				log.Printf("[nativeui] Failed to register font %s: %v", f.family, err)
			}
		}
		radarTheme = theme.NewConfig(radarTokens(theme.Light(), lightPalette), radarTokens(theme.Dark(), darkPalette))
		for _, dark := range []bool{false, true} {
			th := radarTheme.Theme(dark)
			th.Font = fontSans
			p := paletteFor(dark)
			th.Border = p.Border
			th.Surface, th.SurfaceHover, th.SurfacePressed = p.Elevated, p.Hover, p.Active
			th.Scrollbar = p.BorderLight
		}
	})
	return radarTheme
}

func paletteFor(dark bool) *palette {
	if dark {
		return &darkPalette
	}
	return &lightPalette
}

// pal is the palette of the theme the window draws in.
func (a *App) pal() *palette { return paletteFor(a.shell.dark) }

// badgeColors are the web UI's .status-* classes (theme/components.css):
// background, text and border, light then dark.
type badgeColors struct{ bg, fg, border ui.Color }

var statusBadges = map[Tone][2]badgeColors{
	ToneHealthy: {
		{ui.RGB(0xD1, 0xFA, 0xE5), ui.RGB(0x04, 0x78, 0x57), ui.RGB(0x6E, 0xE7, 0xB7)},
		{ui.RGBA(6, 78, 59, 0.5), ui.RGB(0x6E, 0xE7, 0xB7), ui.RGBA(6, 78, 59, 0.4)},
	},
	ToneDegraded: {
		{ui.RGB(0xFE, 0xF3, 0xC7), ui.RGB(0x92, 0x40, 0x0E), ui.RGB(0xFC, 0xD3, 0x4D)},
		{ui.RGBA(120, 53, 15, 0.5), ui.RGB(0xFC, 0xD3, 0x4D), ui.RGBA(120, 53, 15, 0.4)},
	},
	ToneAlert: {
		{ui.RGB(0xFF, 0xED, 0xD5), ui.RGB(0xC2, 0x41, 0x0C), ui.RGB(0xFD, 0xBA, 0x74)},
		{ui.RGBA(124, 45, 18, 0.5), ui.RGB(0xFD, 0xBA, 0x74), ui.RGBA(124, 45, 18, 0.4)},
	},
	ToneUnhealthy: {
		{ui.RGB(0xFE, 0xE2, 0xE2), ui.RGB(0xB9, 0x1C, 0x1C), ui.RGB(0xFC, 0xA5, 0xA5)},
		{ui.RGBA(127, 29, 29, 0.5), ui.RGB(0xFC, 0xA5, 0xA5), ui.RGBA(127, 29, 29, 0.4)},
	},
}

// badge is the web UI's .badge: 12px medium text in a 6px-rounded pill.
func webBadge(c *ui.Context, label string, tone Tone) ui.Element {
	dark := theme.TokensOf(c).Dark
	p := paletteFor(dark)
	colors := badgeColors{p.Elevated, p.Text2, p.Border}
	if b, ok := statusBadges[tone]; ok {
		colors = b[0]
		if dark {
			colors = b[1]
		}
	}
	return ui.Text(c, label).FontSize(12).FontWeight(500).LineHeight(20.0/12).Padding(2, 8).Radius(6).
		Background(colors.bg).TextColor(colors.fg).Border(0.5, colors.border).SingleLine().Shrink(0)
}

// kindBadges are the web UI's kind colors (Badge.tsx KIND) for the workload
// kinds native pages badge; any other kind falls back to the neutral badge.
var kindBadges = map[string][2]badgeColors{
	"Deployment":  tailwindBadge(0xd1fae5, 0x047857, 0x6ee7b7, 0x022c22, 0x34d399, 0x047857),
	"Rollout":     tailwindBadge(0xd1fae5, 0x047857, 0x6ee7b7, 0x022c22, 0x34d399, 0x047857),
	"StatefulSet": tailwindBadge(0xcffafe, 0x155e75, 0x67e8f9, 0x083344, 0x22d3ee, 0x0e7490),
	"DaemonSet":   tailwindBadge(0xccfbf1, 0x115e59, 0x5eead4, 0x042f2e, 0x2dd4bf, 0x0f766e),
}

// tailwindBadge is "bg-X-100 text-X-7/800 border-X-300 dark:bg-X-950/50
// dark:text-X-400 dark:border-X-700/40".
func tailwindBadge(bg, fg, border, darkBg, darkFg, darkBorder uint32) [2]badgeColors {
	return [2]badgeColors{
		{rgbHex(bg), rgbHex(fg), rgbHex(border)},
		{rgbHex(darkBg).Alpha(0.5), rgbHex(darkFg), rgbHex(darkBorder).Alpha(0.4)},
	}
}

// kindBadge is the web UI's <Badge kind={kind} size="sm">.
func kindBadge(c *ui.Context, kind string) ui.Element {
	dark := theme.TokensOf(c).Dark
	p := paletteFor(dark)
	colors := badgeColors{p.Hover.Alpha(0.5), p.Text2, p.Border}
	if b, ok := kindBadges[kind]; ok {
		colors = b[cond(dark, 1, 0)]
	}
	return ui.Text(c, kind).FontSize(12).FontWeight(500).LineHeight(20.0/12).Padding(0, 6).Radius(6).
		Background(colors.bg).TextColor(colors.fg).Border(0.5, colors.border).SingleLine().Shrink(0)
}

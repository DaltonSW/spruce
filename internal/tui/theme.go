package tui

import (
	"image/color"
	"sync"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/style"
	"bloomfx.dev/petals/feedback"
	"bloomfx.dev/petals/help"
	"bloomfx.dev/petals/media/fig"
	"bloomfx.dev/petals/media/fig/fonts"
	"bloomfx.dev/petals/nav"
	"charm.land/lipgloss/v2"
	colorful "github.com/lucasb-eyer/go-colorful"
)

// Every color the UI uses. Base-16 ANSI codes rather than xterm-256 shades, so
// the UI follows the user's terminal theme; gradient stops and background use
// hex.
const (
	// ANSI 0-255 codes
	colAccent = "13" // bright magenta: the primary accent
	colDim    = "8"  // grey: secondary text, empty progress track
	colHelp   = "8"  // grey: done-state border
	colOk     = "10" // bright green
	colErr    = "9"  // bright red
	colPin    = "11" // bright yellow: (pin) badge, DRY RUN tag

	// Hex codes
	dimBorder = "#585858"

	gradientPrimary   = "#ff865b"
	gradientMiddle    = "#fd6f9c"
	gradientSecondary = "#b387fa"

	background = "#121113"
	foreground = "#e6e1eb"
)

var (
	spruceGradientStops = []color.Color{
		lipgloss.Color(gradientPrimary),
		lipgloss.Color(gradientMiddle),
		lipgloss.Color(gradientSecondary),
	}

	titleStyle     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colAccent))
	groupStyle     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colAccent))
	dimStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color(colDim))
	pinStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color(colPin))
	okStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color(colOk))
	errStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color(colErr))
	cursorStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color(colAccent)).Bold(true)
	helpKeyStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colAccent))
	barAccentStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(colAccent))

	rowHoverStyle = lipgloss.NewStyle().Background(lipgloss.Color("#221f26"))

	headerBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(colAccent)).
			Padding(0, 1)

	modalBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(colAccent)).
			Background(lipgloss.Color(background)).
			Padding(1, 3)

	buttonStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color(colDim)).
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(dimBorder)).
			Padding(0, 1)

	buttonHoverStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color(colAccent)).
				Border(lipgloss.RoundedBorder()).
				BorderForeground(lipgloss.Color(colAccent)).
				Padding(0, 1)

	buttonFocusedStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color(colAccent)).
				Border(lipgloss.ThickBorder()).
				BorderForeground(lipgloss.Color(colAccent)).
				Padding(0, 1)

	buttonPrimaryStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color(colOk)).
				Border(lipgloss.RoundedBorder()).
				BorderForeground(lipgloss.Color(colOk)).
				Padding(0, 1)

	buttonPrimaryHoverStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color(colOk)).
				Border(lipgloss.ThickBorder()).
				BorderForeground(lipgloss.Color(colOk)).
				Padding(0, 1)

	chipStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color(colDim))

	chipHoverStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color(colAccent))

	chipActiveStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color(colPin))

	scrollbarStyle = bloom.ScrollbarStyle{
		ThumbStyle: dimStyle,
	}

	scrollbarHoverStyle = bloom.ScrollbarStyle{
		Thumb:      "█",
		ThumbStyle: barAccentStyle,
	}

	bannerPaint = fig.Gradient(
		lipgloss.Color(gradientPrimary),
		lipgloss.Color(gradientMiddle),
		lipgloss.Color(gradientSecondary),
	)

	// Cached banner node so layout passes don't rebuild the FIGlet font chain
	// every frame.
	cachedBanner = fig.Text("spruce").
			Font(fonts.Pagga(), fonts.Future(), fonts.Mini()).
			Paint(bannerPaint).
			Fallback(bloom.Text("spruce").Style(titleStyle))

	// Pre-rendered constant glyphs reused across every row.
	renderedCursor = cursorStyle.Render("▶ ")
	renderedCheck  = okStyle.Render("[x]")
	renderedArrow  = dimStyle.Render(" → ")
	renderedPin    = pinStyle.Render("(pin)")

	dimColorCache sync.Map // map[string]string

	// Memoized petal styles: rebuilt only when the Root's *style.Theme changes
	// (e.g. on tea.ColorProfileMsg), avoiding per-frame style allocations.
	memoDotsSpinner = style.Memo(func(t *style.Theme) feedback.SpinnerStyles {
		st := feedback.SpinnerStylesFor(t.Scope, feedback.Dots, style.Primary)
		st.Label = t.Scope.Muted()
		st.Dull = t.Scope.Muted()
		return st
	})
	memoBrailleSpinner = style.Memo(func(t *style.Theme) feedback.SpinnerStyles {
		st := feedback.SpinnerStylesFor(t.Scope, feedback.Braille, style.Primary)
		st.Label = t.Scope.Muted()
		st.Dull = t.Scope.Muted()
		return st
	})
	memoWarningSpinner = style.Memo(func(t *style.Theme) feedback.SpinnerStyles {
		st := feedback.SpinnerStylesFor(t.Scope, feedback.Dots, style.Warning)
		st.Label = t.Scope.ToneText(style.Warning)
		st.Dull = t.Scope.ToneText(style.Warning)
		return st
	})
	memoOverallBar = style.Memo(func(t *style.Theme) feedback.ProgressStyles {
		st := feedback.ProgressStylesFor(t.Scope, feedback.BlockBar, style.Primary, style.Secondary)
		if t.Depth() <= style.Depth256 {
			st.Color = feedback.GradientAcross(spruceGradientStops...)
		}
		st.Glint = 2400 * time.Millisecond
		st.Percent = t.Scope.Muted()
		st.Detail = t.Scope.Muted()
		return st
	})
	memoRowBars = style.Memo(func(t *style.Theme) [5]feedback.ProgressStyles {
		sc := t.Scope
		active := feedback.ProgressStylesFor(sc, feedback.LineBar, style.Primary, style.Secondary)
		if t.Depth() <= style.Depth256 {
			active.Color = feedback.Gradient(spruceGradientStops...)
		}
		active.Glint = 2400 * time.Millisecond

		muted := feedback.ProgressStylesFor(sc, feedback.LineBar, style.Neutral)
		muted.Fill = sc.Subtle()

		return [5]feedback.ProgressStyles{
			statPending: muted,
			statActive:  active,
			statDone:    feedback.ProgressStylesFor(sc, feedback.LineBar, style.Success),
			statFailed:  feedback.ProgressStylesFor(sc, feedback.LineBar, style.Danger),
			statFetched: muted,
		}
	})
	memoHelpBar = style.Memo(func(t *style.Theme) help.BarStyles {
		st := help.DefaultBarStyles(t.Scope)
		st.Bar = lipgloss.NewStyle().Padding(0, 1)
		st.Hints.Kbd.Key = t.Scope.ToneText(style.Primary).Bold(true)
		st.Hints.Label = t.Scope.Muted()
		return st
	})
	memoModalHelpBar = style.Memo(func(t *style.Theme) help.BarStyles {
		st := help.DefaultBarStyles(t.Scope)
		st.Hints.Kbd.Key = t.Scope.ToneText(style.Primary).Bold(true)
		st.Hints.Label = t.Scope.Muted()
		return st
	})
	memoHelpOverlay = style.Memo(func(t *style.Theme) help.OverlayStyles {
		st := help.DefaultOverlayStyles(t.Scope)
		ov := t.On(style.Overlay)
		st.Hints.Kbd.Key = ov.ToneText(style.Primary).Bold(true)
		return st
	})
	memoStatusBar = style.Memo(func(t *style.Theme) nav.StatusBarStyles {
		return nav.StatusBarStylesFor(t.Scope, nav.StatusFlat)
	})
)

// spruceTheme returns the default true-color Bloom style.Theme for spruce.
func spruceTheme() *style.Theme { return spruceThemeFor(style.DepthTrue) }

// spruceThemeFor builds spruce's Bloom style.Theme fitted to color depth d.
func spruceThemeFor(d style.Depth) *style.Theme {
	var ansi [16]color.Color
	ansi[style.Black] = lipgloss.Color("#1c1a20")
	ansi[style.Red] = lipgloss.Color("#e05d6f")
	ansi[style.Green] = lipgloss.Color("#63cf7a")
	ansi[style.Yellow] = lipgloss.Color("#e5b567")
	ansi[style.Blue] = lipgloss.Color(gradientSecondary)
	ansi[style.Magenta] = lipgloss.Color(gradientMiddle)
	ansi[style.Cyan] = lipgloss.Color("#6cc7e6")
	ansi[style.White] = lipgloss.Color("#d0cad8")
	ansi[style.BrightBlack] = lipgloss.Color("#6e6a78")
	ansi[style.BrightRed] = lipgloss.Color("#ff6b7d")
	ansi[style.BrightGreen] = lipgloss.Color("#7ee787")
	ansi[style.BrightYellow] = lipgloss.Color("#f5c26b")
	ansi[style.BrightBlue] = lipgloss.Color(gradientSecondary)
	ansi[style.BrightMagenta] = lipgloss.Color(gradientMiddle)
	ansi[style.BrightCyan] = lipgloss.Color("#7ad7f0")
	ansi[style.BrightWhite] = lipgloss.Color(foreground)

	return style.New(style.Derive(style.Colors{
		Bg:        lipgloss.Color(background),
		Fg:        lipgloss.Color(foreground),
		ANSI:      ansi,
		Primary:   style.Magenta,
		Secondary: style.Blue,
		Paint:     true,
	}, d))
}

func spruceDotsSpinnerStyles(sc style.Scope) feedback.SpinnerStyles {
	return memoDotsSpinner(sc.Theme())
}

func spruceBrailleSpinnerStyles(sc style.Scope) feedback.SpinnerStyles {
	return memoBrailleSpinner(sc.Theme())
}

func spruceWarningSpinnerStyles(sc style.Scope) feedback.SpinnerStyles {
	return memoWarningSpinner(sc.Theme())
}

func spruceOverallBarStyles(sc style.Scope) feedback.ProgressStyles {
	return memoOverallBar(sc.Theme())
}

func spruceRowBarStyles(sc style.Scope, status pkgStat) feedback.ProgressStyles {
	bars := memoRowBars(sc.Theme())
	if int(status) < len(bars) {
		return bars[status]
	}
	return bars[statPending]
}

func spruceHelpBarStyles(sc style.Scope) help.BarStyles {
	return memoHelpBar(sc.Theme())
}

func spruceModalHelpBarStyles(sc style.Scope) help.BarStyles {
	return memoModalHelpBar(sc.Theme())
}

func spruceHelpOverlayStyles(sc style.Scope) help.OverlayStyles {
	return memoHelpOverlay(sc.Theme())
}

func spruceStatusBarStyles(sc style.Scope) nav.StatusBarStyles {
	return memoStatusBar(sc.Theme())
}

// bannerFonts returns the FIGlet font fallback chain for the spruce wordmark.
// Bloom picks the first font that fits the available column width.
func bannerFonts() []*fig.Font {
	return []*fig.Font{
		fonts.Pagga(),
		fonts.Future(),
		fonts.Mini(),
	}
}

// panelBoxStyle returns a Lip Gloss box style for a backend panel: thick and
// full-color when focused, rounded and dimmed otherwise.
func panelBoxStyle(focused bool, color string) lipgloss.Style {
	switch {
	case focused && color != "":
		return lipgloss.NewStyle().
			Border(lipgloss.ThickBorder()).
			BorderForeground(lipgloss.Color(color)).
			Padding(0, 1)
	case focused:
		return lipgloss.NewStyle().
			Border(lipgloss.ThickBorder()).
			BorderForeground(lipgloss.Color(colAccent)).
			Padding(0, 1)
	case color != "":
		return lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(dimColor(color))).
			Padding(0, 1)
	default:
		return lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(dimBorder)).
			Padding(0, 1)
	}
}

// panelHoverBoxStyle highlights an unfocused panel's border on pointer hover.
func panelHoverBoxStyle(color string) lipgloss.Style {
	borderColor := colAccent
	if color != "" {
		borderColor = color
	}
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(borderColor)).
		Padding(0, 1)
}

// statusBoxStyle returns a rounded panel box style with the given border color.
func statusBoxStyle(color string) lipgloss.Style {
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(color)).
		Padding(0, 1)
}

// dimColor mutes a hex color mostly via saturation, only lightly darkening, so
// the hue stays identifiable. An unparseable color is returned unchanged.
func dimColor(hex string) string {
	if v, ok := dimColorCache.Load(hex); ok {
		return v.(string)
	}
	c, err := colorful.Hex(hex)
	if err != nil {
		dimColorCache.Store(hex, hex)
		return hex
	}
	h, s, l := c.Hsl()
	out := colorful.Hsl(h, s*0.5, l*0.85).Clamped().Hex()
	dimColorCache.Store(hex, out)
	return out
}

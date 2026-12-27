package tui

import (
	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/fig"
	"bloomfx.dev/bloom/fig/fonts"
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
	colHelp   = "8"  // grey: help footer, done-state border
	colGroup  = "14" // bright cyan: footer group labels
	colOk     = "10" // bright green
	colErr    = "9"  // bright red
	colPin    = "11" // bright yellow: (pin) badge, DRY RUN tag

	// Hex codes
	dimBorder = "#585858"

	gradientPrimary   = "#ff865b"
	gradientMiddle    = "#fd6f9c"
	gradientSecondary = "#b387fa"

	background = "#121113"
)

var (
	titleStyle     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colAccent))
	groupStyle     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colAccent))
	dimStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color(colDim))
	pinStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color(colPin))
	okStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color(colOk))
	errStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color(colErr))
	cursorStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color(colAccent)).Bold(true)
	helpStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color(colHelp))
	helpKeyStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colAccent))
	helpGroupStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colGroup))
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

	toastBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(colPin)).
			Background(lipgloss.Color(background)).
			Padding(0, 1)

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

	// Pre-rendered constant glyphs reused across every row.
	renderedCursor = cursorStyle.Render("▶ ")
	renderedCheck  = okStyle.Render("[x]")
	renderedArrow  = dimStyle.Render(" → ")
	renderedPin    = pinStyle.Render("(pin)")
	renderedLBrack = dimStyle.Render("[")
	renderedRBrack = dimStyle.Render("]")
)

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
	c, err := colorful.Hex(hex)
	if err != nil {
		return hex
	}
	h, s, l := c.Hsl()
	return colorful.Hsl(h, s*0.5, l*0.85).Clamped().Hex()
}

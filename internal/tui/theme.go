package tui

import (
	"charm.land/lipgloss/v2"
	colorful "github.com/lucasb-eyer/go-colorful"
	"github.com/superstarryeyes/bit/ansifonts"
)

// Every color the UI uses. Base-16 ANSI codes rather than xterm-256 shades, so
// the UI follows the user's terminal theme; gradPalette needs hex for
// colorful.Hex.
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

	background   = "#121113"
	colorSuccess = ""
	colorError   = ""
	colorWarning = ""
	colorPinned  = ""
)

// gradPalette is the loading border's cyclic color loop. A dim base dominates
// so the accents read as a compact "comet" rather than a uniform glow.
var gradPalette = []colorful.Color{
	mustHex(dimBorder),
	mustHex(dimBorder),
	mustHex(dimBorder),
	mustHex(dimBorder),
	mustHex(dimBorder),
	mustHex(dimBorder),
	mustHex(dimBorder),
	mustHex(gradientPrimary),
	mustHex(gradientMiddle),
	mustHex(gradientSecondary),
	mustHex(dimBorder),
}

func mustHex(s string) colorful.Color {
	c, err := colorful.Hex(s)
	if err != nil {
		panic(err)
	}
	return c
}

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

	// Pre-rendered constant glyphs reused across every row.
	renderedCursor = cursorStyle.Render("▶ ")
	renderedCheck  = okStyle.Render("[x]")
	renderedArrow  = dimStyle.Render(" → ")
	renderedPin    = pinStyle.Render("(pin)")
	renderedLBrack = dimStyle.Render("[")
	renderedRBrack = dimStyle.Render("]")
)

// 8bitfortress
// bettervcr
// boldpixels
// digitaldisco
// ember
// lycheesoda
// rockbox
// snap

const bannerFont = "bettervcr"

func getBannerOpts() ansifonts.RenderOptions {
	opts := ansifonts.DefaultRenderOptions()

	opts.TextColor = gradientPrimary

	// Spacing
	opts.CharSpacing = 2
	opts.ScaleFactor = 0.5

	// Gradient
	opts.GradientColor = gradientSecondary
	opts.UseGradient = true
	opts.GradientDirection = ansifonts.LeftRight

	// Shadow
	opts.ShadowEnabled = true
	opts.ShadowStyle = ansifonts.MediumShade
	// opts.ShadowHorizontalOffset = 2
	// opts.ShadowVerticalOffset = 2

	return opts
}

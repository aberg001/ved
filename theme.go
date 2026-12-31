package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
)

// Palette holds every color the UI paints with.
type Palette struct {
	Bg       tcell.Color // screen background
	Fg       tcell.Color // default text
	NumFg    tcell.Color // gutter line numbers
	DelFg    tcell.Color // diff: removed
	AddFg    tcell.Color // diff: added
	ModFg    tcell.Color // diff: changed
	MoveFg   tcell.Color // diff: moved/copied overlay
	DotBg    tcell.Color // background of the dot line
	RangeBg  tcell.Color // background of an addressed :foo range
	GapFg    tcell.Color // "N lines deleted" note
	StatusBg tcell.Color
	StatusFg tcell.Color
	ErrBg    tcell.Color
	ErrFg    tcell.Color
	HistCur  tcell.Color // history pane: current command
	HistBody tcell.Color // history pane: command body
	HistHint tcell.Color // history pane: hints / dim rows
}

var darkPalette = Palette{
	Bg:       tcell.NewHexColor(0x1e1e1e),
	Fg:       tcell.NewHexColor(0xe6e6e6),
	NumFg:    tcell.ColorSteelBlue,
	DelFg:    tcell.ColorRed,
	AddFg:    tcell.ColorGreen,
	ModFg:    tcell.ColorYellow,
	MoveFg:   tcell.ColorTeal,
	DotBg:    tcell.ColorDarkSlateGray,
	RangeBg:  tcell.ColorNavy,
	GapFg:    tcell.ColorGray,
	StatusBg: tcell.ColorDarkBlue,
	StatusFg: tcell.ColorWhite,
	ErrBg:    tcell.ColorDarkRed,
	ErrFg:    tcell.ColorWhite,
	HistCur:  tcell.ColorYellow,
	HistBody: tcell.ColorTeal,
	HistHint: tcell.ColorGray,
}

var lightPalette = Palette{
	Bg:       tcell.NewHexColor(0xf7f7f7),
	Fg:       tcell.NewHexColor(0x202020),
	NumFg:    tcell.ColorRoyalBlue,
	DelFg:    tcell.ColorOrangeRed,
	AddFg:    tcell.ColorDarkGreen,
	ModFg:    tcell.ColorOrange,
	MoveFg:   tcell.ColorDarkCyan,
	DotBg:    tcell.ColorLightGray,
	RangeBg:  tcell.ColorLightCyan,
	GapFg:    tcell.ColorDarkGray,
	StatusBg: tcell.ColorDarkSlateGray,
	StatusFg: tcell.ColorWhite,
	ErrBg:    tcell.ColorOrangeRed,
	ErrFg:    tcell.ColorWhite,
	HistCur:  tcell.ColorOrange,
	HistBody: tcell.ColorDarkCyan,
	HistHint: tcell.ColorDarkGray,
}

// theme is the active palette. themeName is the name :set theme reports.
var theme = darkPalette
var themeName = "dark"

// userThemes are the themes last loaded from ~/.ved/themes.json.
var userThemes = map[string]Palette{}

// colorNames is the shared list for themes and syntax rules.
// cyan and magenta keep the names syntax.conf already uses.
var colorNames = map[string]tcell.Color{
	"black":         tcell.ColorBlack,
	"red":           tcell.ColorRed,
	"green":         tcell.ColorGreen,
	"yellow":        tcell.ColorYellow,
	"blue":          tcell.ColorBlue,
	"magenta":       tcell.ColorPurple,
	"cyan":          tcell.ColorTeal,
	"white":         tcell.ColorWhite,
	"gray":          tcell.ColorGray,
	"grey":          tcell.ColorGray,
	"orange":        tcell.ColorOrangeRed,
	"darkred":       tcell.ColorDarkRed,
	"darkgreen":     tcell.ColorDarkGreen,
	"darkblue":      tcell.ColorDarkBlue,
	"darkcyan":      tcell.ColorDarkCyan,
	"darkmagenta":   tcell.ColorDarkMagenta,
	"darkyellow":    tcell.ColorOlive,
	"brown":         tcell.ColorOlive,
	"navy":          tcell.ColorNavy,
	"teal":          tcell.ColorTeal,
	"silver":        tcell.ColorSilver,
	"maroon":        tcell.ColorMaroon,
	"olive":         tcell.ColorOlive,
	"lime":          tcell.ColorLime,
	"aqua":          tcell.ColorAqua,
	"fuchsia":       tcell.ColorFuchsia,
	"purple":        tcell.ColorPurple,
	"steelblue":     tcell.ColorSteelBlue,
	"royalblue":     tcell.ColorRoyalBlue,
	"darkslategray": tcell.ColorDarkSlateGray,
	"darkslategrey": tcell.ColorDarkSlateGray,
	"lightgray":     tcell.ColorLightGray,
	"lightgrey":     tcell.ColorLightGray,
	"darkgray":      tcell.ColorDarkGray,
	"darkgrey":      tcell.ColorDarkGray,
	"lightcyan":     tcell.ColorLightCyan,
}

// themeKeys are the JSON fields a user theme may set, besides base.
var themeKeys = map[string]func(*Palette, tcell.Color){
	"bg":       func(p *Palette, c tcell.Color) { p.Bg = c },
	"fg":       func(p *Palette, c tcell.Color) { p.Fg = c },
	"numFg":    func(p *Palette, c tcell.Color) { p.NumFg = c },
	"delFg":    func(p *Palette, c tcell.Color) { p.DelFg = c },
	"addFg":    func(p *Palette, c tcell.Color) { p.AddFg = c },
	"modFg":    func(p *Palette, c tcell.Color) { p.ModFg = c },
	"moveFg":   func(p *Palette, c tcell.Color) { p.MoveFg = c },
	"dotBg":    func(p *Palette, c tcell.Color) { p.DotBg = c },
	"rangeBg":  func(p *Palette, c tcell.Color) { p.RangeBg = c },
	"gapFg":    func(p *Palette, c tcell.Color) { p.GapFg = c },
	"statusBg": func(p *Palette, c tcell.Color) { p.StatusBg = c },
	"statusFg": func(p *Palette, c tcell.Color) { p.StatusFg = c },
	"errBg":    func(p *Palette, c tcell.Color) { p.ErrBg = c },
	"errFg":    func(p *Palette, c tcell.Color) { p.ErrFg = c },
	"histCur":  func(p *Palette, c tcell.Color) { p.HistCur = c },
	"histBody": func(p *Palette, c tcell.Color) { p.HistBody = c },
	"histHint": func(p *Palette, c tcell.Color) { p.HistHint = c },
}

func currentTheme() string { return themeName }

// withThemeBg keeps an explicit background, such as the dot line, and
// otherwise paints the theme background. A style that sets only a
// foreground leaves the background at the terminal default, which shows
// up as a box on every space.
func withThemeBg(st tcell.Style) tcell.Style {
	_, bg, _ := st.Decompose()
	if bg == tcell.ColorDefault {
		return st.Background(theme.Bg)
	}
	return st
}

func themesPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".ved", "themes.json"), nil
}

// parseColor accepts a name from colorNames, or #rgb / #rrggbb.
func parseColor(spec string) (tcell.Color, error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return 0, fmt.Errorf("empty color")
	}
	if strings.HasPrefix(s, "#") {
		hex := s[1:]
		if len(hex) == 3 {
			hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
		}
		if len(hex) != 6 {
			return 0, fmt.Errorf("bad color: %s", spec)
		}
		n, err := strconv.ParseUint(hex, 16, 32)
		if err != nil {
			return 0, fmt.Errorf("bad color: %s", spec)
		}
		return tcell.NewHexColor(int32(n)), nil
	}
	if c, ok := colorNames[strings.ToLower(s)]; ok {
		return c, nil
	}
	return 0, fmt.Errorf("unknown color: %s", spec)
}

func builtinPalette(name string) (Palette, bool) {
	switch name {
	case "dark":
		return darkPalette, true
	case "light":
		return lightPalette, true
	}
	return Palette{}, false
}

// loadUserThemes replaces the user theme set from ~/.ved/themes.json.
// A missing file clears user themes and is not an error.
// A file that cannot be parsed leaves the previous user themes in place.
func loadUserThemes() error {
	path, err := themesPath()
	if err != nil {
		return err
	}
	loaded, err := readThemesFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			userThemes = map[string]Palette{}
			return nil
		}
		return err
	}
	userThemes = loaded
	return nil
}

func readThemesFile(path string) (map[string]Palette, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string]map[string]string
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("themes: %v", err)
	}
	out := make(map[string]Palette, len(raw))
	// light and dark start from the built-in palette, so a partial
	// override keeps the colors it does not name. Other themes inherit
	// the overridden light or dark when the file defines one.
	for _, name := range []string{"light", "dark"} {
		fields, ok := raw[name]
		if !ok {
			continue
		}
		base, err := themeBase(name, fields, builtinBase)
		if err != nil {
			return nil, err
		}
		p, err := paletteFromFields(name, fields, base)
		if err != nil {
			return nil, err
		}
		out[name] = p
	}
	effective := func(baseName string) (Palette, bool) {
		if p, ok := out[baseName]; ok {
			return p, true
		}
		return builtinPalette(baseName)
	}
	for name, fields := range raw {
		if name == "light" || name == "dark" {
			continue
		}
		base, err := themeBase(name, fields, effective)
		if err != nil {
			return nil, err
		}
		p, err := paletteFromFields(name, fields, base)
		if err != nil {
			return nil, err
		}
		out[name] = p
	}
	return out, nil
}

func builtinBase(name string) (Palette, bool) {
	return builtinPalette(name)
}

func themeBase(name string, fields map[string]string, lookup func(string) (Palette, bool)) (Palette, error) {
	baseName, ok := fields["base"]
	if !ok || baseName == "" {
		return Palette{}, fmt.Errorf("theme %s: missing base", name)
	}
	base, ok := lookup(baseName)
	if !ok {
		return Palette{}, fmt.Errorf("theme %s: base must be light or dark", name)
	}
	return base, nil
}

func paletteFromFields(name string, fields map[string]string, base Palette) (Palette, error) {
	for key, val := range fields {
		if key == "base" {
			continue
		}
		set, ok := themeKeys[key]
		if !ok {
			return Palette{}, fmt.Errorf("theme %s: unknown key %s", name, key)
		}
		c, err := parseColor(val)
		if err != nil {
			return Palette{}, fmt.Errorf("theme %s: %s: %v", name, key, err)
		}
		set(&base, c)
	}
	return base, nil
}

// selectTheme reloads ~/.ved/themes.json and activates name.
// The active theme stays unchanged when the reload or the name fails.
func selectTheme(name string) error {
	if err := loadUserThemes(); err != nil {
		return err
	}
	if p, ok := userThemes[name]; ok {
		theme = p
		themeName = name
		return nil
	}
	if p, ok := builtinPalette(name); ok {
		theme = p
		themeName = name
		return nil
	}
	return fmt.Errorf("unknown theme: %s", name)
}

// applyUserTheme uses a themes.json override of the active theme, if the
// file defines one. Startup calls this after the themes file loads.
func applyUserTheme() {
	if p, ok := userThemes[themeName]; ok {
		theme = p
	}
}

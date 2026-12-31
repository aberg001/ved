package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestParseColor(t *testing.T) {
	c, err := parseColor("#dc322f")
	if err != nil || c != tcell.NewHexColor(0xdc322f) {
		t.Fatalf("hex: %v %v", c, err)
	}
	c, err = parseColor("#f00")
	if err != nil || c != tcell.NewHexColor(0xff0000) {
		t.Fatalf("short hex: %v %v", c, err)
	}
	c, err = parseColor("SteelBlue")
	if err != nil || c != tcell.ColorSteelBlue {
		t.Fatalf("name: %v %v", c, err)
	}
	if _, err := parseColor("blurple"); err == nil || !strings.Contains(err.Error(), "unknown color") {
		t.Fatalf("unknown: %v", err)
	}
}

func TestSampleThemesLoad(t *testing.T) {
	got, err := readThemesFile("sample-themes.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"light", "dark", "solarized-dark", "solarized-light", "gruvbox-dark", "nord", "dracula", "catppuccin-mocha"} {
		if _, ok := got[name]; !ok {
			t.Fatalf("missing %s", name)
		}
	}
	if got["light"] != lightPalette {
		t.Fatalf("sample light differs from the built-in: %+v", got["light"])
	}
	if got["dark"] != darkPalette {
		t.Fatalf("sample dark differs from the built-in: %+v", got["dark"])
	}
	if got["solarized-light"].Bg != tcell.NewHexColor(0xfdf6e3) {
		t.Fatalf("solarized-light bg %v", got["solarized-light"].Bg)
	}
	if got["nord"].DelFg != tcell.NewHexColor(0xbf616a) {
		t.Fatalf("nord del %v", got["nord"].DelFg)
	}
}

func TestThemeFileRejectsBadInput(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	got, err := readThemesFile(write("builtin.json", `{"dark":{"base":"dark","bg":"#010203"},"mine":{"base":"dark"}}`))
	if err != nil {
		t.Fatalf("dark override: %v", err)
	}
	if got["dark"].Bg != tcell.NewHexColor(0x010203) {
		t.Fatalf("dark override bg %v", got["dark"].Bg)
	}
	if got["dark"].Fg != darkPalette.Fg {
		t.Fatalf("partial dark override dropped fg %v", got["dark"].Fg)
	}
	if got["mine"].Bg != tcell.NewHexColor(0x010203) {
		t.Fatalf("base dark did not inherit the override: %v", got["mine"].Bg)
	}
	if _, err := readThemesFile(write("key.json", `{"mine":{"base":"dark","nope":"red"}}`)); err == nil {
		t.Fatal("unknown key was accepted")
	}
	if _, err := readThemesFile(write("color.json", `{"mine":{"base":"light","fg":"blurple"}}`)); err == nil {
		t.Fatal("unknown color was accepted")
	}
	if _, err := readThemesFile(write("base.json", `{"mine":{"fg":"red"}}`)); err == nil {
		t.Fatal("missing base was accepted")
	}
}

func TestSetThemeSelectsAndReports(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Cleanup(func() {
		userThemes = map[string]Palette{}
		theme = darkPalette
		themeName = "dark"
	})

	ved := filepath.Join(home, ".ved")
	if err := os.Mkdir(ved, 0755); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("sample-themes.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ved, "themes.json"), src, 0644); err != nil {
		t.Fatal(err)
	}

	next, _, err := Apply(EditState{}, ":set theme=nord")
	if err != nil || next.StickyErr != "" {
		t.Fatalf("select: %v %q", err, next.StickyErr)
	}
	if currentTheme() != "nord" || theme.Bg != tcell.NewHexColor(0x2e3440) {
		t.Fatalf("active %s bg %v", currentTheme(), theme.Bg)
	}

	next, _, err = Apply(next, ":set theme")
	if err != nil || next.Msg != "theme nord" {
		t.Fatalf("show: %v %q", err, next.Msg)
	}

	next, _, err = Apply(next, ":set theme=nope")
	if err != nil || next.StickyErr != "unknown theme: nope" {
		t.Fatalf("unknown: %v %q", err, next.StickyErr)
	}
	if currentTheme() != "nord" {
		t.Fatalf("unknown theme changed active to %s", currentTheme())
	}

	next, _, err = Apply(next, ":set lightmode")
	if err != nil || currentTheme() != "light" {
		t.Fatalf("lightmode: %v %q %s", err, next.StickyErr, currentTheme())
	}
}

func TestThemeBackgroundCoversSpaces(t *testing.T) {
	t.Cleanup(func() {
		theme = darkPalette
		themeName = "dark"
	})
	theme = lightPalette
	themeName = "light"

	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Fini() })
	s.SetSize(40, 12)
	ui := &UI{
		screen:    s,
		list:      NewList("t.txt", []string{"hello world", "second line"}),
		syn:       LoadSyntaxDB(""),
		editLines: []string{""},
	}
	ui.draw()
	cells, w, _ := s.GetContents()
	// Row 0 is not the dot line. The space between the words must use
	// the theme background, same as the letters.
	space := cells[9] // "    hello world", space at column 9 when numbers are off
	_, bg, _ := space.Style.Decompose()
	if bg != lightPalette.Bg {
		t.Fatalf("space background %v, want %v", bg, lightPalette.Bg)
	}
	_, letterBg, _ := cells[4].Style.Decompose()
	if letterBg != lightPalette.Bg {
		t.Fatalf("letter background %v, want %v", letterBg, lightPalette.Bg)
	}
	_ = w

	// Rows below the last command must keep the theme background.
	h := 12
	cells, _, _ = s.GetContents()
	last := cells[(h-1)*w]
	_, histBg, _ := last.Style.Decompose()
	if histBg != lightPalette.Bg {
		t.Fatalf("history pane bottom background %v, want %v", histBg, lightPalette.Bg)
	}
}

func TestLightDarkOverrideBuiltins(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Cleanup(func() {
		userThemes = map[string]Palette{}
		theme = darkPalette
		themeName = "dark"
	})
	ved := filepath.Join(home, ".ved")
	if err := os.Mkdir(ved, 0755); err != nil {
		t.Fatal(err)
	}
	body := `{"light":{"base":"light","histCur":"navy"},"dark":{"base":"dark","bg":"#010203"}}`
	if err := os.WriteFile(filepath.Join(ved, "themes.json"), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if err := selectTheme("light"); err != nil {
		t.Fatal(err)
	}
	if theme.HistCur != tcell.ColorNavy || theme.Bg != lightPalette.Bg {
		t.Fatalf("light override hist %v bg %v", theme.HistCur, theme.Bg)
	}
	if err := selectTheme("dark"); err != nil {
		t.Fatal(err)
	}
	if theme.Bg != tcell.NewHexColor(0x010203) || theme.Fg != darkPalette.Fg {
		t.Fatalf("dark override bg %v fg %v", theme.Bg, theme.Fg)
	}
}

func TestMissingThemesFileKeepsBuiltins(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Cleanup(func() {
		userThemes = map[string]Palette{}
		theme = darkPalette
		themeName = "dark"
	})
	if err := loadUserThemes(); err != nil {
		t.Fatal(err)
	}
	if err := selectTheme("dark"); err != nil {
		t.Fatal(err)
	}
	if err := selectTheme("nord"); err == nil {
		t.Fatal("nord loaded with no themes file")
	}
}

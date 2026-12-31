package main

import "testing"

func TestSetTheme(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Cleanup(func() {
		userThemes = map[string]Palette{}
		theme = darkPalette
		themeName = "dark"
	})
	st := EditState{}
	next, _, err := Apply(st, ":set lightmode")
	if err != nil || next.StickyErr != "" {
		t.Fatalf("lightmode errored: %v %q", err, next.StickyErr)
	}
	next, _, err = Apply(next, ":set darkmode")
	if err != nil || next.StickyErr != "" {
		t.Fatalf("darkmode errored: %v %q", err, next.StickyErr)
	}
	next, _, err = Apply(next, ":set bogus")
	if err != nil {
		t.Fatalf("bogus failed Apply: %v", err)
	}
	if next.StickyErr != "unknown option: bogus" {
		t.Fatalf("want unknown-option error, got %q", next.StickyErr)
	}
}

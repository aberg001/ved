package main

import (
	"strings"
	"testing"
)

func TestLongLine(t *testing.T) {
	big := strings.Repeat("y", 5000)
	st, errs := applyScript([]string{big, "tail"},
		"1s/y/Y/", "1s/y$/Z/", "g/y/s/y/Y/g", "1c\n"+big+"\n.", "1i\n"+big+"\n.",
		"1,2j", "$", "1t2", "2m0", "1a\n"+big+"\n.",
	)
	if len(errs) > 0 {
		t.Fatalf("%v", errs[0])
	}
	if len(st.Lines) != 4 {
		t.Fatalf("lines=%d", len(st.Lines))
	}
}

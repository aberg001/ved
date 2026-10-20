package main

import "strings"

func splitInitial(initial string) []string {
	if initial == "" {
		return nil
	}
	lines := strings.Split(initial, "\n")
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	return lines
}

func applyScript(lines []string, cmds ...string) (EditState, []error) {
	st := EditState{
		Lines:    append([]string(nil), lines...),
		Dot:      len(lines),
		Marks:    map[byte]int{},
		Filename: "t.txt",
	}
	var errs []error
	for _, c := range cmds {
		next, _, err := Apply(st, c)
		st = next
		if err != nil {
			errs = append(errs, err)
		}
	}
	return st, errs
}

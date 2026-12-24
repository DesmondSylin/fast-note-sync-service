package websocket_router

import "testing"

func TestDecideNoteWrite(t *testing.T) {
	for _, strategy := range []string{"", "manualMerge", "newTimeMerge", "ignoreTimeMerge"} {
		for _, supported := range []bool{false, true} {
			for _, resolved := range []bool{false, true} {
				for _, base := range []string{"1", "", "missing"} {
					missing := base == "missing"
					check := func(local, server string, sent []string, want noteDecision) {
						t.Helper()
						if got := decideNoteWrite(strategy, base, local, server, missing, sent, supported, resolved); got != want {
							t.Fatalf("%q supported=%v resolved=%v base=%s local=%s server=%s sent=%v got %v want %v", strategy, supported, resolved, base, local, server, sent, got, want)
						}
					}
					check("2", "2", nil, sameNote)
					fallback := legacyNote
					if strategy == "" && (supported || resolved) {
						fallback = conflictNote
						if base == "1" {
							fallback = mergeNote
						}
					}
					check("4", "3", nil, fallback)
					hit := fallback
					if supported && !resolved {
						hit = acceptNote
					}
					check("4", "2", []string{"2"}, hit)
					if base == "1" {
						check("1", "3", nil, rejectNote)
						if supported && !resolved {
							check("1", "2", []string{"2"}, acceptNote)
						} else {
							check("1", "2", []string{"2"}, rejectNote)
						}
						if supported || resolved {
							check("4", "1", nil, acceptNote)
						} else {
							check("4", "1", nil, legacyNote)
						}
					}
				}
			}
		}
	}
}

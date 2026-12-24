package websocket_router

import "slices"

type noteDecision int

const (
	legacyNote noteDecision = iota
	sameNote
	acceptNote
	rejectNote
	mergeNote
	conflictNote
)

func decideNoteWrite(strategy, base, local, server string, missing bool, sent []string, supported, resolved bool) noteDecision {
	if server == local {
		return sameNote
	}
	known := base != "" && !missing
	if known && server == base && (supported || resolved) || supported && !resolved && slices.Contains(sent, server) {
		return acceptNote
	}
	if known && local == base {
		return rejectNote
	}
	if strategy == "" && (supported || resolved) {
		if known {
			return mergeNote
		}
		return conflictNote
	}
	return legacyNote
}

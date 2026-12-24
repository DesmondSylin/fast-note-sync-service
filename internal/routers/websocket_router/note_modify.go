package websocket_router

import (
	"errors"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/code"
	"github.com/haierkeys/fast-note-sync-service/pkg/diff"
	"github.com/haierkeys/fast-note-sync-service/pkg/logger"
	"github.com/haierkeys/fast-note-sync-service/pkg/timex"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"go.uber.org/zap"
)

func noteFields(c *pkgapp.WebsocketClient, entry, vault, path, ctx, base, local, server string) []zap.Field {
	return []zap.Field{zap.String(logger.FieldTraceID, c.TraceID), zap.Int64(logger.FieldUID, c.User.UID), zap.String("vault", vault), zap.String(logger.FieldPath, path), zap.String("context", ctx), zap.String("clientName", c.ClientName()), zap.String("clientType", c.ClientType()), zap.String("clientVersion", c.ClientVersion()), zap.String("offlineSyncStrategy", c.OfflineSyncStrategy()), zap.String("baseHash", base), zap.String("contentHash", local), zap.String("serverHash", server), zap.String("entry", entry)}
}

func (h *NoteWSHandler) writeNote(c *pkgapp.WebsocketClient, svc service.NoteService, request dto.NoteModifyOrCreateRequest, check *dto.NoteUpdateCheckRequest) {
	ctx, uid, strategy := c.Context(), c.User.UID, c.OfflineSyncStrategy()
	respond := func(status *code.Code, action string) {
		c.ToResponse(status.WithVault(request.Vault).WithContext(request.Context), action)
	}
	fail := func(err error) {
		h.App.Logger().Error("NoteModify failed", zap.Error(err), zap.String("path", request.Path))
		c.ToResponse(code.ErrorNoteModifyOrCreateFailed.WithData(dto.NoteModifyAckMessage{Path: request.Path}).WithVault(request.Vault).WithContext(request.Context).WithPath(request.Path), NoteModifyAck)
	}
	ack := func(last int64, rejected bool) {
		respond(code.Success.WithData(dto.NoteModifyAckMessage{Path: request.Path, PathHash: request.PathHash, ContentHash: request.ContentHash, LastTime: last, Rejected: rejected}), NoteModifyAck)
	}
	deleted := func(n *domain.Note) {
		respond(code.Success.WithData(dto.NoteSyncDeleteMessage{Path: n.Path, PathHash: n.PathHash, Ctime: n.Ctime, Mtime: n.Mtime, Size: n.Size, UpdatedTimestamp: n.UpdatedTimestamp}), NoteSyncDelete)
	}
	c.DiffMergePathsMu.Lock()
	_, registered := c.DiffMergePaths[request.Path]
	delete(c.DiffMergePaths, request.Path)
	c.DiffMergePathsMu.Unlock()
	fileCreated := false
	for range 3 {
		p := request
		mode, n, _, err := svc.UpdateCheckWithNote(ctx, uid, check)
		if err != nil {
			fail(err)
			return
		}
		state := service.NoteWriteState(n)
		p.Expected = &state
		logDecision := func(reason string) {
			h.App.Logger().Info(reason, noteFields(c, "NoteModify", p.Vault, p.Path, p.Context, p.BaseHash, request.ContentHash, state.Hash)...)
		}
		merged, notify := false, false
		if state.Exists && !state.Deleted {
			decision := decideNoteWrite(strategy, p.BaseHash, p.ContentHash, state.Hash, p.BaseHashMissing, p.SentHashes, p.SentHashesSupported, p.IsConflictResolved)
			switch decision {
			case sameNote:
				if mode == "UpdateMtime" {
					respond(code.Success.WithData(dto.NoteSyncMtimeMessage{Path: n.Path, Ctime: n.Ctime, Mtime: n.Mtime, UpdatedTimestamp: n.UpdatedTimestamp}), NoteSyncMtime)
				} else {
					ack(n.UpdatedTimestamp, false)
				}
				return
			case rejectNote:
				// A read-only check must never update mtime, even if the client version has since become current.
				probe := *check
				probe.ContentHash = ""
				probe.Mtime = 0
				_, current, _, err := svc.UpdateCheckWithNote(ctx, uid, &probe)
				if err != nil || current == nil {
					fail(errors.New("cannot refresh rejected note"))
					return
				}
				logDecision("reject stale note")
				ack(0, true)
				if current.Action == domain.NoteActionDelete {
					deleted(current)
				} else {
					respond(code.Success.WithData(dto.NoteSyncModifyMessage{Path: current.Path, PathHash: current.PathHash, Content: current.Content, ContentHash: current.ContentHash, Ctime: current.Ctime, Mtime: current.Mtime, UpdatedTimestamp: current.UpdatedTimestamp}), NoteSyncModify)
				}
				return
			case legacyNote, mergeNote, conflictNote:
				manual := strategy == "manualMerge" && (p.BaseHashMissing || p.BaseHash == "" || p.BaseHash != state.Hash)
				legacyMerge := registered && strategy != "" && strategy != "manualMerge" && p.BaseHash != state.Hash
				if decision != legacyNote || manual || legacyMerge {
					base, found := "", false
					if !p.BaseHashMissing && p.BaseHash != "" {
						history, e := h.App.NoteHistoryService.GetByNoteIDAndHash(ctx, uid, n.ID, p.BaseHash)
						if e != nil && !manual {
							fail(e)
							return
						}
						if history != nil {
							base, found = history.Content, true
						} else if decision == mergeNote && n.ContentLastSnapshotHash == p.BaseHash {
							base, found = n.ContentLastSnapshot, true
						}
					}
					if decision == legacyNote && (!found || manual && base == "") {
						base = n.Content
					}
					first := strategy == "ignoreTimeMerge" || p.Mtime <= n.Mtime
					var result diff.MergeResult
					if !manual && found {
						result, err = diff.MergeTexts(base, p.Content, n.Content, first)
						if err != nil {
							fail(err)
							return
						}
					}
					if manual || !found || result.HasConflict {
						if !legacyMerge {
							logDecision("note conflict")
							data := map[string]any{"path": p.Path, "pathHash": p.PathHash, "serverContent": n.Content, "serverHash": state.Hash}
							if found || manual {
								data["baseContent"] = base
							}
							respond(code.ErrorSyncConflict.WithData(data), NoteSyncNeedPush)
							return
						}
						result.Content, err = diff.MergeTextsIgnoreConflictIgnoreDelete(base, p.Content, n.Content, first)
						if err != nil {
							fail(err)
							return
						}
						if !fileCreated {
							_, err = h.App.ConflictService.CreateConflictFile(ctx, uid, &dto.ConflictFileRequest{Vault: p.Vault, OriginalPath: p.Path, ClientContent: p.Content, ClientContentHash: p.ContentHash, Ctime: p.Ctime, Mtime: p.Mtime})
							if err != nil {
								fail(err)
								return
							}
							fileCreated = true
						}
						notify = true
					}
					merged = true
					p.Content = result.Content
					p.ContentHash = util.EncodeHash32(p.Content)
					p.Mtime = timex.Now().UnixMilli()
				}
			}
		}
		_, note, err := svc.ModifyOrCreate(ctx, uid, &p, true, n)
		if errors.Is(err, service.ErrNoteChanged) {
			logDecision("retry changed note")
			continue
		}
		if errors.Is(err, code.ErrorStaleReviveRejected) && n != nil {
			ack(0, false)
			deleted(n)
			return
		}
		if err != nil {
			fail(err)
			return
		}
		if notify {
			logDecision("note conflict")
			respond(code.ErrorSyncConflict.WithData(dto.NoteSyncNeedPushMessage{Path: p.Path, PathHash: p.PathHash}), NoteSyncNeedPush)
		}
		if note == nil {
			ack(0, false)
			return
		}
		update := code.Success.WithData(dto.NoteSyncModifyMessage{Path: note.Path, PathHash: note.PathHash, Content: note.Content, ContentHash: note.ContentHash, Ctime: note.Ctime, Mtime: note.Mtime, UpdatedTimestamp: note.UpdatedTimestamp}).WithVault(p.Vault)
		// A syncing sender only accepts the merged body in its request context.
		if merged {
			ack(0, false)
			respond(update, NoteSyncModify)
		} else {
			ack(note.UpdatedTimestamp, false)
		}
		c.BroadcastResponse(update, merged || !(strategy != "" && registered && p.IsConflictResolved), NoteSyncModify)
		return
	}
	fail(service.ErrNoteChanged)
}

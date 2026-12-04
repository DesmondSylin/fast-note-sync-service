package websocket_router

import (
	"encoding/binary"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/code"
	"github.com/haierkeys/fast-note-sync-service/pkg/systemsync"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
)

const sysChunkSize = 512 * 1024

var SysActions = []string{"SysProfileList", "SysProfileCreate", "SysProfileRename", "SysProfileDelete", "SysUnitList", "SysUnitManifest", "SysUnitPrepare", "SysUnitCommit", "SysHistoryList", "SysHistoryHash", "SysBlobDownload"}

type sysRequest struct {
	service.SysManifest
	Vault          string `json:"vault"`
	Context        string `json:"context"`
	Name           string `json:"name"`
	VersionID      int64  `json:"version_id"`
	IncludeDeleted bool   `json:"include_deleted"`
	BeforeID       int64  `json:"before_id"`
	Limit          int    `json:"limit"`
	Hash           string `json:"hash"`
	SessionID      string `json:"session_id"`
}
type sysUpload struct {
	client  *pkgapp.WebsocketClient
	uid     int64
	vault   string
	expires time.Time
	sizes   map[string]int64
	buffers map[string][]byte
	chunks  map[string]map[uint32]bool
	mu      sync.Mutex
}
type SystemWSHandler struct {
	*WSHandler
	sessions sync.Map
}

func NewSystemWSHandler(a *app.App) *SystemWSHandler {
	return &SystemWSHandler{WSHandler: NewWSHandler(a)}
}
func (h *SystemWSHandler) fail(c *pkgapp.WebsocketClient, action, context string, err error) {
	c.ToResponse(code.ErrorInvalidParams.WithDetails(err.Error()).WithContext(context), action+"Ack")
}
func (h *SystemWSHandler) Handle(c *pkgapp.WebsocketClient, msg *pkgapp.WebSocketMessage) {
	var request sysRequest
	valid, errs := c.BindAndValidWithAction(msg.Type, msg.Data, &request)
	if !valid {
		var identity struct {
			Context string `json:"context"`
		}
		c.BindAndValidWithAction(msg.Type, msg.Data, &identity)
		h.fail(c, msg.Type, identity.Context, fmt.Errorf("%s", errs.ErrorsToString()))
		return
	}
	if c.User == nil || strings.TrimSpace(request.Vault) == "" {
		h.fail(c, msg.Type, request.Context, fmt.Errorf("vault and authentication required"))
		return
	}
	if !util.VerifyVaultAccess(c.Vaults, request.Vault) || !pkgapp.VerifyPermissions(c.Scope, "ws", c.ClientType(), resolveRBACFunction(msg.Type)) {
		h.fail(c, msg.Type, request.Context, fmt.Errorf("permission denied"))
		return
	}
	ctx := c.Context()
	uid := c.User.UID
	vault, err := h.App.VaultService.GetByName(ctx, uid, request.Vault)
	if err != nil {
		h.fail(c, msg.Type, request.Context, err)
		return
	}
	request.VaultID = vault.ID
	svc := h.App.SystemFileService
	result := map[string]any{}
	switch msg.Type {
	case "SysProfileList":
		result["profiles"], err = svc.ListProfiles(ctx, uid, vault.ID)
	case "SysProfileCreate":
		result["profile"], err = svc.CreateProfile(ctx, uid, vault.ID, request.Name)
	case "SysProfileRename":
		err = svc.RenameProfile(ctx, uid, vault.ID, request.ProfileID, request.Name)
	case "SysProfileDelete":
		err = svc.DeleteProfile(ctx, uid, vault.ID, request.ProfileID)
	case "SysUnitList":
		result["units"], err = h.App.SystemFileRepo.ListUnits(ctx, uid, vault.ID, request.ProfileID, request.IncludeDeleted)
	case "SysUnitManifest":
		result["version"], result["files"], err = svc.Manifest(ctx, uid, vault.ID, request.VersionID)
	case "SysHistoryList":
		result["versions"], err = svc.History(ctx, uid, vault.ID, request.ProfileID, request.UnitKey, request.BeforeID, request.Limit)
	case "SysHistoryHash":
		result["exists"], err = svc.HasHistoryHash(ctx, uid, vault.ID, request.ProfileID, request.UnitKey, request.Hash)
	case "SysUnitCommit":
		result["version"], err = svc.Commit(ctx, uid, request.SysManifest)
	case "SysUnitPrepare":
		var missing []string
		missing, err = svc.Prepare(ctx, uid, request.SysManifest)
		if err == nil {
			id := uuid.NewString()
			session := &sysUpload{client: c, uid: uid, vault: request.Vault, expires: time.Now().Add(10 * time.Minute), sizes: map[string]int64{}, buffers: map[string][]byte{}, chunks: map[string]map[uint32]bool{}}
			for _, hash := range missing {
				for _, file := range request.Files {
					if file.BlobHash == hash {
						session.sizes[hash] = file.Size
						break
					}
				}
			}
			h.sessions.Store(id, session)
			time.AfterFunc(10*time.Minute, func() { h.sessions.Delete(id) })
			result["missing"] = missing
			result["session_id"] = id
		}
	case "SysBlobDownload":
		var files []domain.SysVersionFile
		_, files, err = svc.Manifest(ctx, uid, vault.ID, request.VersionID)
		if err == nil {
			found := false
			for _, file := range files {
				if file.BlobHash == request.Hash {
					found = true
					break
				}
			}
			if !found {
				err = fmt.Errorf("blob not in authorized version")
				break
			}
			var data []byte
			data, err = svc.ReadBlob(ctx, uid, request.Hash)
			if err != nil {
				break
			}
			id := request.SessionID
			if parsed, parseErr := uuid.Parse(id); parseErr != nil || parsed.String() != id {
				err = fmt.Errorf("invalid download session")
				break
			}
			result["session_id"] = id
			result["hash"] = request.Hash
			result["size"] = len(data)
			c.ToResponse(code.Success.WithData(result).WithVault(request.Vault).WithContext(request.Context), msg.Type+"Ack")
			chunks := (len(data) + sysChunkSize - 1) / sysChunkSize
			if chunks == 0 {
				chunks = 1
			}
			for index := 0; index < chunks; index++ {
				start := index * sysChunkSize
				end := min(start+sysChunkSize, len(data))
				frame := make([]byte, 104+end-start)
				copy(frame, id)
				binary.BigEndian.PutUint32(frame[36:40], uint32(index))
				copy(frame[40:104], request.Hash)
				copy(frame[104:], data[start:end])
				if err = c.SendBinary("01", frame); err != nil {
					return
				}
			}
			return
		}
	default:
		err = fmt.Errorf("unknown system action")
	}
	if err != nil {
		h.fail(c, msg.Type, request.Context, err)
		return
	}
	c.ToResponse(code.Success.WithData(result).WithVault(request.Vault).WithContext(request.Context), msg.Type+"Ack")
}

func (h *SystemWSHandler) Upload(c *pkgapp.WebsocketClient, data []byte) {
	if c.User == nil || len(data) < 104 || c.Context().Err() != nil {
		return
	}
	id := string(data[:36])
	hash := string(data[40:104])
	index := binary.BigEndian.Uint32(data[36:40])
	payload := data[104:]
	fail := func(err error) { h.fail(c, "SysBlobUpload", id, err) }
	if !pkgapp.VerifyPermissions(c.Scope, "ws", c.ClientType(), "config_w") {
		fail(fmt.Errorf("permission denied"))
		return
	}
	value, ok := h.sessions.Load(id)
	if !ok {
		fail(fmt.Errorf("unknown upload session"))
		return
	}
	session := value.(*sysUpload)
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.client != c || session.uid != c.User.UID || time.Now().After(session.expires) || !util.VerifyVaultAccess(c.Vaults, session.vault) {
		fail(fmt.Errorf("invalid upload session owner"))
		return
	}
	completed, err := session.accept(hash, index, payload)
	if err != nil {
		h.sessions.Delete(id)
		fail(err)
		return
	}
	if completed != nil {
		if err = h.App.SystemFileService.WriteBlob(c.Context(), session.uid, hash, completed); err != nil {
			fail(err)
			return
		}
		delete(session.buffers, hash)
		delete(session.chunks, hash)
	}
	c.ToResponse(code.Success.WithData(map[string]any{"session_id": id, "hash": hash, "chunk_index": index}).WithContext(id), "SysBlobUploadAck")
}

// accept assembles only hashes and sizes authorized by prepare; caller holds mu.
func (session *sysUpload) accept(hash string, index uint32, payload []byte) ([]byte, error) {
	size, ok := session.sizes[hash]
	if !ok {
		return nil, fmt.Errorf("unexpected blob hash")
	}
	chunks := (size + sysChunkSize - 1) / sysChunkSize
	if chunks == 0 {
		chunks = 1
	}
	offset := int64(index) * sysChunkSize
	expected := min(int64(sysChunkSize), size-offset)
	if int64(index) >= chunks || expected < 0 || int64(len(payload)) != expected {
		return nil, fmt.Errorf("invalid chunk size or index")
	}
	if session.buffers[hash] == nil {
		session.buffers[hash] = make([]byte, size)
		session.chunks[hash] = map[uint32]bool{}
	}
	copy(session.buffers[hash][offset:], payload)
	session.chunks[hash][index] = true
	if int64(len(session.chunks[hash])) != chunks {
		return nil, nil
	}
	data := session.buffers[hash]
	if systemsync.Hash(data) != hash {
		return nil, fmt.Errorf("blob hash mismatch")
	}
	return data, nil
}

package service

import (
	"context"
	"encoding/json"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	domainmocks "github.com/haierkeys/fast-note-sync-service/internal/domain/mocks"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestNoteWriteState(t *testing.T) {
	var req dto.NoteModifyOrCreateRequest
	require.NoError(t, json.Unmarshal([]byte(`{"expected":{"Exists":true}}`), &req))
	require.Nil(t, req.Expected)
	for _, state := range []dto.NoteWriteState{{}, {Exists: true, Deleted: true, Hash: "3"}, {Exists: true, Hash: "1"}, {Exists: true, Hash: "3"}} {
		repo := new(domainmocks.MockNoteRepository)
		svc := NewNoteService(nil, repo, nil, nil, nil, nil, stubVaultService{}, stubFolderService{}, nil, nil, nil, nil)
		n := &domain.Note{ID: 7, ContentHash: "3", Content: "three", Version: 3, UpdatedTimestamp: 123}
		before := *n
		repo.On("GetAllByPathHash", mock.Anything, "h", int64(1), int64(1)).Return(n, nil).Once()
		match := NoteWriteState(n) == state
		if match {
			repo.On("Update", mock.Anything, n, int64(1)).Return(n, nil).Once()
		}
		_, got, err := svc.ModifyOrCreate(context.Background(), 1, &dto.NoteModifyOrCreateRequest{Expected: &state, Path: "a.md", PathHash: "h", Content: "four", ContentHash: "4"}, true, &domain.Note{ContentHash: "1"})
		if match {
			require.NoError(t, err)
			require.Equal(t, "4", got.ContentHash)
			require.EqualValues(t, 4, n.Version)
		} else {
			require.ErrorIs(t, err, ErrNoteChanged)
			require.Equal(t, before, *n)
			require.Equal(t, "3", got.ContentHash)
		}
		repo.AssertExpectations(t)
	}
}

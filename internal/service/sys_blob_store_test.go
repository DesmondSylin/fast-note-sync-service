package service

import (
	"bytes"
	"context"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/domain/mocks"
	"github.com/haierkeys/fast-note-sync-service/pkg/systemsync"
	"github.com/stretchr/testify/mock"
	"os"
	"testing"
)

func TestSysBlobStore(t *testing.T) {
	repo := &mocks.MockSystemFileRepository{}
	store := SysBlobStore{Root: t.TempDir(), Repository: repo, Locks: &systemsync.BlobLocks{}}
	ctx := context.Background()
	data := []byte{0, 255, 13, 10, 128}
	hash := systemsync.Hash(data)
	file, err := store.Path(1, hash)
	if err != nil {
		t.Fatal(err)
	}
	if store.Write(ctx, 1, hash, []byte("wrong")) == nil {
		t.Fatal("accepted wrong hash")
	}
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("left invalid file", err)
	}
	repo.On("PutBlob", mock.Anything, mock.MatchedBy(func(blob *domain.SysBlob) bool {
		return blob.Hash == hash && blob.Size == int64(len(data)) && !blob.LastUploadedAt.IsZero()
	})).Return(nil).Twice()
	for range 2 {
		if err = store.Write(ctx, 1, hash, data); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(stored, data) {
		t.Fatal("bytes differ", err)
	}
	repo.On("GetBlob", mock.Anything, int64(1), hash).Return(&domain.SysBlob{Size: int64(len(data))}, nil)
	release := store.Locks.Lock(1, []string{hash})
	read, err := store.ReadLocked(ctx, 1, hash)
	release()
	if err != nil || !bytes.Equal(read, data) {
		t.Fatal("read differs", err)
	}
	entries, err := os.ReadDir(store.Root + "/vault/u_1/blob/" + hash[:2])
	if err != nil || len(entries) != 1 {
		t.Fatal("unexpected stored files", entries, err)
	}
	repo.AssertExpectations(t)
}

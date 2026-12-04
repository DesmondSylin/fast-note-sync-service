package websocket_router

import (
	"bytes"
	"github.com/haierkeys/fast-note-sync-service/pkg/systemsync"
	"testing"
)

func TestSysUploadChunks(t *testing.T) {
	data := bytes.Repeat([]byte{0, 255, 13}, sysChunkSize)
	hash := systemsync.Hash(data)
	session := &sysUpload{sizes: map[string]int64{hash: int64(len(data))}, buffers: map[string][]byte{}, chunks: map[string]map[uint32]bool{}}
	if _, err := session.accept("unexpected", 0, nil); err == nil {
		t.Fatal("accepted unprepared hash")
	}
	if _, err := session.accept(hash, 100, nil); err == nil {
		t.Fatal("accepted invalid index")
	}
	got, err := session.accept(hash, 1, data[sysChunkSize:2*sysChunkSize])
	if err != nil || got != nil {
		t.Fatal("incomplete blob accepted", err)
	}
	got, err = session.accept(hash, 0, data[:sysChunkSize])
	if err != nil || got != nil {
		t.Fatal(err)
	}
	got, err = session.accept(hash, 2, data[2*sysChunkSize:])
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("assembly differs", err)
	}
	corrupt := append([]byte{}, data[2*sysChunkSize:]...)
	corrupt[0] ^= 255
	if _, err = session.accept(hash, 2, corrupt); err == nil {
		t.Fatal("accepted hash mismatch")
	}
}

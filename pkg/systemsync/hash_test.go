package systemsync

import (
	"encoding/hex"
	"github.com/haierkeys/fast-note-sync-service/internal/testutil"
	"testing"
)

func TestHashVectors(t *testing.T) {
	var vectors struct {
		Files []struct {
			ID       string
			RelPath  string `json:"rel_path"`
			BytesHex string `json:"bytes_hex"`
			BlobHash string `json:"blob_hash"`
			NormHash string `json:"norm_hash"`
		}
		Units []struct {
			Files    []HashFile
			UnitHash string `json:"unit_hash"`
		}
	}
	if err := testutil.LoadSystemFileVectors(&vectors); err != nil {
		t.Fatal(err)
	}
	for _, v := range vectors.Files {
		t.Run(v.ID, func(t *testing.T) {
			raw, err := hex.DecodeString(v.BytesHex)
			if err != nil {
				t.Fatal(err)
			}
			if Hash(raw) != v.BlobHash {
				t.Error("blob hash differs")
			}
			if NormHash(v.RelPath, raw) != v.NormHash {
				t.Error("normalized hash differs")
			}
		})
	}
	for _, v := range vectors.Units {
		if UnitHash(v.Files) != v.UnitHash {
			t.Error("unit hash differs")
		}
	}
}

package systemsync

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"path"
	"sort"
)

// Hash returns the SHA-256 of the original bytes.
func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// NormHash ignores UTF-8 BOM and newline differences only for text extensions.
func NormHash(relPath string, data []byte) string {
	switch path.Ext(relPath) {
	case ".json", ".css", ".js", ".md", ".txt":
		data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		data = bytes.ReplaceAll(data, []byte("\r"), []byte("\n"))
	}
	return Hash(data)
}

type HashFile struct {
	RelPath  string `json:"rel_path"`
	NormHash string `json:"norm_hash"`
}

// UnitHash sorts UTF-8 paths by bytes without modifying the caller's manifest.
func UnitHash(files []HashFile) string {
	sorted := append([]HashFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].RelPath < sorted[j].RelPath })
	h := sha256.New()
	for _, file := range sorted {
		h.Write([]byte(file.RelPath + "\x00" + file.NormHash + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

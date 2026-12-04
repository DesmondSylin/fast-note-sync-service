package testutil

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// LoadSystemFileVectors loads the single workspace fixture into a typed destination.
func LoadSystemFileVectors(destination any) error {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		return fmt.Errorf("cannot locate system file fixture helper")
	}
	path := filepath.Join(filepath.Dir(source), "../../../spec/system-file-sync-vectors.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("expected workspace layout: spec/system-file-sync-vectors.json beside obsidian-fast-note-sync/ and fast-note-sync-service/: %w", err)
	}
	return json.Unmarshal(data, destination)
}

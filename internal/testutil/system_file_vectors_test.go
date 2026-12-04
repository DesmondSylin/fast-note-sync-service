package testutil

import "testing"

func TestSystemFileVectors(t *testing.T) {
	var vectors struct {
		SchemaVersion int `json:"schema_version"`
	}
	if err := LoadSystemFileVectors(&vectors); err != nil {
		t.Fatal(err)
	}
	if vectors.SchemaVersion != 1 {
		t.Fatal("unsupported fixture schema")
	}
}

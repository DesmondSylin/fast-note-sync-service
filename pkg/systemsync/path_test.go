package systemsync

import (
	"github.com/haierkeys/fast-note-sync-service/internal/testutil"
	"testing"
)

func TestPathVectors(t *testing.T) {
	var vectors struct {
		Classification []struct {
			Path      string
			ConfigDir string `json:"config_dir"`
			OtherDir  string `json:"other_dir"`
			Category  string
			UnitKey   string `json:"unit_key"`
		}
		Invalid []struct {
			Category string
			UnitKey  string `json:"unit_key"`
			RelPath  string `json:"rel_path"`
		} `json:"invalid_paths"`
	}
	if err := testutil.LoadSystemFileVectors(&vectors); err != nil {
		t.Fatal(err)
	}
	for _, v := range vectors.Classification {
		c, k := Classify(v.Path, v.ConfigDir, v.OtherDir)
		if c != v.Category || k != v.UnitKey {
			t.Errorf("%s: got %s %s", v.Path, c, k)
		}
	}
	for _, v := range vectors.Invalid {
		if ValidateManifest(v.Category, v.UnitKey, ".obsidian", "upload", []string{v.RelPath}) == nil {
			t.Errorf("accepted invalid path: %q", v.RelPath)
		}
	}
}

func TestManifestEvents(t *testing.T) {
	for _, v := range []struct{ category, key, file string }{{"snippets", "snippets/a.css", "a.css"}, {"system", "root/app.json", "app.json"}} {
		if err := ValidateManifest(v.category, v.key, ".custom", "delete", nil); err != nil {
			t.Fatal(err)
		}
		if ValidateManifest(v.category, v.key, ".custom", "delete", []string{v.file}) == nil {
			t.Fatal("delete accepted files")
		}
		if err := ValidateManifest(v.category, v.key, ".custom", "upload", []string{v.file}); err != nil {
			t.Fatal(err)
		}
	}
	if ValidateManifest("core", "root/../plugins/fast-note-sync", ".obsidian", "delete", nil) == nil {
		t.Fatal("accepted traversal")
	}
	if ValidOtherDir(".settings", ".settings") {
		t.Fatal("accepted receiving config directory")
	}
}

func TestOverlappingDirectories(t *testing.T) {
	for _, v := range []struct {
		a, b    string
		overlap bool
	}{{".tools", ".tools/scripts", true}, {".tools/scripts", ".tools", true}, {".tools", ".tools", false}, {".tools", ".tools-extra", false}} {
		if OverlappingDirectories(v.a, v.b) != v.overlap {
			t.Fatal(v)
		}
	}
}

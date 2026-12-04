package systemsync

import (
	"fmt"
	"path"
	"strings"
)

var systemFiles = map[string]bool{"app.json": true, "appearance.json": true, "community-plugins.json": true, "hotkeys.json": true, "core-plugins.json": true, "types.json": true}
var programFiles = map[string]bool{"main.js": true, "manifest.json": true, "styles.css": true}

func ValidPath(value string) bool {
	if value == "" || strings.ContainsAny(value, "\\\x00") || strings.HasPrefix(value, "/") {
		return false
	}
	for _, part := range strings.Split(value, "/") {
		if strings.TrimSpace(part) == "" || part == ".." || part == "." || strings.Contains(part, ":") {
			return false
		}
	}
	return true
}

func ValidConfigDir(value string) bool {
	return ValidPath(value) && !strings.Contains(value, "/") && strings.HasPrefix(value, ".")
}

func ValidOtherDir(directory, configDir string) bool {
	if !ValidConfigDir(configDir) || !ValidPath(directory) || directory == configDir || strings.HasPrefix(directory, configDir+"/") {
		return false
	}
	for _, part := range strings.Split(directory, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

// Classify maps a vault-relative path to its category and stable unit key.
func Classify(file, configDir, otherDir string) (string, string) {
	if !ValidPath(file) || !ValidConfigDir(configDir) {
		return "", ""
	}
	if otherDir != "" {
		if ValidOtherDir(otherDir, configDir) && strings.HasPrefix(file, otherDir+"/") {
			return "other", "other/" + otherDir
		}
		return "", ""
	}
	if !strings.HasPrefix(file, configDir+"/") {
		return "", ""
	}
	relative := strings.TrimPrefix(file, configDir+"/")
	parts := strings.Split(relative, "/")
	if len(parts) == 1 {
		if path.Ext(relative) != ".json" || relative == "workspace.json" || relative == "workspace-mobile.json" {
			return "", ""
		}
		if systemFiles[relative] {
			return "system", "root/" + relative
		}
		return "core", "root/" + relative
	}
	if len(parts) >= 3 && parts[0] == "plugins" && parts[1] != "fast-note-sync" {
		suffix := "#data"
		if len(parts) == 3 && programFiles[parts[2]] {
			suffix = "#program"
		}
		return "plugins", "plugins/" + parts[1] + suffix
	}
	if len(parts) >= 3 && parts[0] == "themes" {
		return "themes", "themes/" + parts[1]
	}
	if len(parts) == 2 && parts[0] == "snippets" && path.Ext(parts[1]) == ".css" {
		return "snippets", "snippets/" + parts[1]
	}
	return "", ""
}

// ValidateManifest validates keys before event-specific file membership checks.
func ValidateManifest(category, key, configDir, event string, files []string) error {
	fail := func() error { return fmt.Errorf("invalid system file manifest: %s %s", category, key) }
	if !ValidConfigDir(configDir) || !ValidPath(key) {
		return fail()
	}
	parts := strings.Split(key, "/")
	root := ""
	single := ""
	pluginPart := ""
	switch category {
	case "plugins":
		if len(parts) != 2 || parts[0] != "plugins" {
			return fail()
		}
		name, sub, ok := strings.Cut(parts[1], "#")
		if !ok || name == "" || name == "fast-note-sync" || (sub != "program" && sub != "data") {
			return fail()
		}
		root = configDir + "/plugins/" + name
		pluginPart = sub
	case "themes":
		if len(parts) != 2 || parts[0] != "themes" {
			return fail()
		}
		root = configDir + "/" + key
	case "snippets", "system", "core":
		if len(parts) != 2 {
			return fail()
		}
		single = parts[1]
		if category == "snippets" {
			root = configDir + "/snippets"
		} else {
			root = configDir
		}
		c, k := Classify(root+"/"+single, configDir, "")
		if c != category || k != key {
			return fail()
		}
	case "other":
		if !strings.HasPrefix(key, "other/") || !ValidOtherDir(strings.TrimPrefix(key, "other/"), configDir) {
			return fail()
		}
		root = strings.TrimPrefix(key, "other/")
	default:
		return fail()
	}
	if event == "delete" {
		if len(files) != 0 {
			return fail()
		}
		return nil
	}
	if event != "upload" && event != "backup" {
		return fail()
	}
	if single != "" && len(files) != 1 {
		return fail()
	}
	seen := map[string]bool{}
	for _, file := range files {
		if !ValidPath(file) || seen[file] {
			return fail()
		}
		seen[file] = true
		if single != "" && file != single {
			return fail()
		}
		if pluginPart == "program" && !programFiles[file] {
			return fail()
		}
		if pluginPart == "data" && programFiles[file] {
			return fail()
		}
		other := ""
		if category == "other" {
			other = root
		}
		c, k := Classify(root+"/"+file, configDir, other)
		if c != category || k != key {
			return fail()
		}
	}
	return nil
}

// OverlappingDirectories compares segment boundaries; identical roots are one unit.
func OverlappingDirectories(a, b string) bool {
	return a != b && (strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/"))
}

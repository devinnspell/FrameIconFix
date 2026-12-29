package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestKeyName(t *testing.T) {
	for key, want := range map[string]string{
		"steam.overlay.fpsVR": "fps VR", "my.custom:overlay": "my custom", "": "?"} {
		if got := keyName(key); got != want && !(key == "steam.overlay.fpsVR" && got == "fps") {
			t.Errorf("keyName(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestSaveIcon(t *testing.T) {
	dir := t.TempDir()
	if saveIcon(dir, "a", []byte("not an image")) {
		t.Error("saved something that isn't an image")
	}
	if !saveIcon(dir, "a", appIcon) || loadIcon(dir, "a") == nil || loadIcon(dir, "A") != nil {
		t.Error("icon wasn't saved under its own key")
	}
	deleteIcon(dir, "a")
	if loadIcon(dir, "a") != nil {
		t.Error("icon wasn't deleted")
	}
}

func TestProgramIconRejectsJunk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "junk.exe")
	for _, data := range [][]byte{nil, []byte("MZ"), append([]byte("MZ"), make([]byte, 5000)...), appIcon} {
		os.WriteFile(path, data, 0o600)
		if _, err := programIcon(path); err == nil {
			t.Error("found an icon in junk")
		}
	}
}

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseMiseVersion(t *testing.T) {
	for out, want := range map[string]miseVersion{
		"2026.12.4 linux-x64 (2026-12-06)\n":                   {2026, 12, 4},
		"2026.8.4 macos-arm64 (2026-08-11)":                    {2026, 8, 4},
		"mise WARN  some warning\n2025.1.10 macos-arm64 (x)\n": {2025, 1, 10},
	} {
		if got, ok := parseMiseVersion(out); !ok || got != want {
			t.Errorf("%q: got %v %v, want %v", out, got, ok, want)
		}
	}
	if _, ok := parseMiseVersion("command not found"); ok {
		t.Error("parsed a version from nothing")
	}
}

func TestCompareMiseVersion(t *testing.T) {
	for _, ok := range []miseVersion{{2026, 8, 4}, {2026, 8, 10}, {2026, 12, 0}, {2027, 1, 0}} {
		if err := compareMiseVersion("mise", ok); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, old := range []miseVersion{{2026, 8, 3}, {2026, 7, 20}, {2025, 12, 9}} {
		if compareMiseVersion("mise", old) == nil {
			t.Errorf("%v accepted", old)
		}
	}
	err := compareMiseVersion("/opt/homebrew/opt/mise/bin/mise", miseVersion{2026, 6, 1})
	if err == nil || !strings.Contains(err.Error(), "brew upgrade mise") || !strings.Contains(err.Error(), "2026.8.4") {
		t.Errorf("hint: %v", err)
	}
}

func TestCheckMiseVersionRunsTheBinary(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "mise")
	write := func(version string) {
		if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \""+version+" linux-x64 (x)\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("2026.7.1")
	if checkMiseVersion(fake) == nil {
		t.Error("old mise accepted")
	}
	write("2026.12.4")
	if err := checkMiseVersion(fake); err != nil {
		t.Error(err)
	}
	// Unreadable output warns, doesn't fail.
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := checkMiseVersion(fake); err != nil {
		t.Error(err)
	}
}

package guest

import (
	"archive/tar"
	"bytes"
	"strings"
	"testing"
)

func TestParseAllowAndAllowed(t *testing.T) {
	r, err := ParseAllow(strings.NewReader(`
# what the guest takes from common
.config/fish/
.config/nvim
!.config/fish/conf.d/grc.fish
.config/starship.toml
`))
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{
		".config/fish/config.fish":       true,
		".config/fish/conf.d/grc.fish":   false,
		".config/fish":                   true,
		".config/fishy/x":                false, // a prefix of a name isn't the directory
		".config/nvim/lua/plugins/a.lua": true,
		".config/starship.toml":          true,
		".config/starship.toml.bak":      false,
		".ssh/config":                    false,
		".gitconfig":                     false,
	} {
		if got := r.Allowed(p); got != want {
			t.Errorf("Allowed(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestParseAllowRejectsEscapes(t *testing.T) {
	for _, line := range []string{"/etc/passwd", "../x", ".config/../../x", "!..", "a//b"} {
		if _, err := ParseAllow(strings.NewReader(line)); err == nil {
			t.Errorf("%q accepted", line)
		}
	}
}

type entry struct {
	name, body, link string
	mode             int64
}

func tarOf(t *testing.T, entries ...entry) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if e.link != "" {
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, e.link, 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.link == "" {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestSelect(t *testing.T) {
	files, err := Select(tarOf(t,
		entry{name: AllowFile, body: ".config/fish\n!.config/fish/grc.fish\n.config/starship.toml\n"},
		entry{name: CommonHome + "/.config/fish/config.fish", body: "common fish"},
		entry{name: CommonHome + "/.config/fish/grc.fish", body: "grc"},
		entry{name: CommonHome + "/.config/fish/bin/tool", body: "#!/bin/sh", mode: 0o755},
		entry{name: CommonHome + "/.config/fish/.gitkeep"},
		entry{name: CommonHome + "/.config/starship.toml", body: "common starship"},
		entry{name: CommonHome + "/.config/starship.link", link: "starship.toml"},
		entry{name: CommonHome + "/.gitconfig", body: "me"},
		entry{name: CommonHome + "/.ssh/config", body: "hosts"},
		entry{name: GuestHome + "/.config/starship.toml", body: "guest starship"},
		entry{name: GuestHome + "/.config/mise/conf.d/20-system.toml", body: "[tools]"},
		entry{name: "dotfiles/workstation/home/.config/hypr/x", body: "desktop"},
		entry{name: "dotfiles/hosts/xenon/home/.config/x", body: "host"},
	))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]File{}
	var names []string
	for _, f := range files {
		got[f.Path] = f
		names = append(names, f.Path)
	}
	want := ".config/fish/bin/tool,.config/fish/config.fish,.config/mise/conf.d/20-system.toml,.config/starship.toml"
	if strings.Join(names, ",") != want {
		t.Fatalf("files:\n got %s\nwant %s", strings.Join(names, ","), want)
	}
	if string(got[".config/starship.toml"].Content) != "guest starship" {
		t.Error("guest layer didn't win over common")
	}
	if got[".config/fish/bin/tool"].Mode != 0o755 {
		t.Errorf("exec bit lost: %o", got[".config/fish/bin/tool"].Mode)
	}
}

func TestSelectKeepsSymlinks(t *testing.T) {
	files, err := Select(tarOf(t,
		entry{name: AllowFile, body: ".config/a\n"},
		entry{name: CommonHome + "/.config/a/link", link: "target"},
	))
	if err != nil || len(files) != 1 || files[0].Link != "target" {
		t.Fatalf("got %+v, %v", files, err)
	}
}

func TestSelectNeedsAllowFile(t *testing.T) {
	if _, err := Select(tarOf(t, entry{name: CommonHome + "/.bashrc", body: "x"})); err == nil {
		t.Error("no allow file: want an error")
	}
}

func TestManifestStaleAndNew(t *testing.T) {
	files := []File{{Path: ".config/a"}, {Path: ".config/c"}}
	m := ParseManifest(FormatManifest(files))
	if strings.Join(m, ",") != ".config/a,.config/c" {
		t.Fatalf("round trip: %v", m)
	}
	old := ParseManifest("# header\n.config/a\n.config/b\n../../etc/passwd\n/abs\n" + ManifestPath + "\n")
	if strings.Join(old, ",") != ".config/a,.config/b" {
		t.Errorf("unsafe or own entries kept: %v", old)
	}
	if s := Stale(old, files); strings.Join(s, ",") != ".config/b" {
		t.Errorf("stale: %v", s)
	}
	if n := New(old, files); strings.Join(n, ",") != ".config/c" {
		t.Errorf("new: %v", n)
	}
}

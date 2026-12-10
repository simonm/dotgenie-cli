package cli

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/simonm/dotgenie/internal/guest"
)

// localRemote is a guest whose home is a local directory: the scripts run
// under sh with HOME set to it.
type localRemote struct{ home string }

func (l localRemote) Name() string { return "local" }

func (l localRemote) Run(script string, stdin []byte, stdout io.Writer) error {
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = l.home
	cmd.Env = append(os.Environ(), "HOME="+l.home)
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stdout = stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func commitAll(t *testing.T, dir string) {
	t.Helper()
	run(t, dir, "add", "-A")
	run(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "x")
}

// guestRepo is a dotfiles repo with an allowlist, common files the guest
// takes and some it doesn't, and a guest layer.
func guestRepo(t *testing.T) string {
	d := t.TempDir()
	run(t, d, "init", "-q")
	writeRepoFile(t, filepath.Join(d, guest.AllowFile), ".config/fish\n!.config/fish/conf.d/grc.fish\n.config/starship.toml\n")
	writeRepoFile(t, filepath.Join(d, guest.CommonHome, ".config/fish/config.fish"), "fish\n")
	writeRepoFile(t, filepath.Join(d, guest.CommonHome, ".config/fish/conf.d/grc.fish"), "grc\n")
	writeRepoFile(t, filepath.Join(d, guest.CommonHome, ".config/starship.toml"), "common\n")
	writeRepoFile(t, filepath.Join(d, guest.CommonHome, ".gitconfig"), "me\n")
	writeRepoFile(t, filepath.Join(d, guest.GuestHome, ".config/mise/conf.d/20-system.toml"), "[tools]\n")
	writeRepoFile(t, filepath.Join(d, guest.GuestHome, ".local/bin/hello"), "#!/bin/sh\necho hi\n")
	if err := os.Chmod(filepath.Join(d, guest.GuestHome, ".local/bin/hello"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("config.fish", filepath.Join(d, guest.CommonHome, ".config/fish/link.fish")); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, filepath.Join(d, ".gitignore"), "dotfiles/common/home/.config/fish/fish_variables\n")
	commitAll(t, d)
	// Ignored machine state in a layer directory, and an uncommitted edit.
	writeRepoFile(t, filepath.Join(d, guest.CommonHome, ".config/fish/fish_variables"), "SETUVAR TOKEN:secret\n")
	writeRepoFile(t, filepath.Join(d, guest.CommonHome, ".config/fish/config.fish"), "fish, uncommitted\n")
	return d
}

func readHome(t *testing.T, home, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, rel))
	if err != nil {
		return "(missing)"
	}
	return string(b)
}

func TestPushGuest(t *testing.T) {
	repo := guestRepo(t)
	home := t.TempDir()
	writeRepoFile(t, filepath.Join(home, ".config/starship.toml"), "theirs\n")
	writeRepoFile(t, filepath.Join(home, ".bashrc"), "theirs\n")
	// The remote's own directory modes must survive the push.
	for dir, mode := range map[string]os.FileMode{home: 0o751, filepath.Join(home, ".config"): 0o750} {
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
	}
	r := localRemote{home: home}
	opts := pushGuestOpts{Stamp: "STAMP"}

	var out bytes.Buffer
	if err := pushGuest(repo, r, opts, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for dir, mode := range map[string]os.FileMode{home: 0o751, filepath.Join(home, ".config"): 0o750} {
		if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != mode {
			t.Errorf("%s: mode %v, want %v (%v)", dir, fi.Mode().Perm(), mode, err)
		}
	}
	if fi, err := os.Stat(filepath.Join(home, ".local/bin/hello")); err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Errorf("exec bit lost on .local/bin/hello: %v %v", fi, err)
	}
	for rel, want := range map[string]string{
		".config/fish/config.fish":                 "fish\n", // committed version
		".config/starship.toml":                    "common\n",
		".config/starship.toml.dotgenie-bak.STAMP": "theirs\n",
		".config/mise/conf.d/20-system.toml":       "[tools]\n",
		".bashrc":                                  "theirs\n",
		".config/fish/conf.d/grc.fish":             "(missing)",
		".config/fish/fish_variables":              "(missing)",
		".gitconfig":                               "(missing)",
	} {
		if got := readHome(t, home, rel); got != want {
			t.Errorf("%s: got %q, want %q", rel, got, want)
		}
	}
	if fi, err := os.Lstat(filepath.Join(home, ".config/fish/config.fish")); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Errorf("config.fish should be a real file: %v %v", fi, err)
	}
	if m := guest.ParseManifest(readHome(t, home, guest.ManifestPath)); len(m) != 5 {
		t.Errorf("manifest: %v", m)
	}
	if target, err := os.Readlink(filepath.Join(home, ".config/fish/link.fish")); err != nil || target != "config.fish" {
		t.Errorf("symlink not kept: %q %v", target, err)
	}
	if !strings.Contains(out.String(), "uncommitted changes") {
		t.Errorf("no note about the uncommitted edit:\n%s", out.String())
	}

	// A second push leaves a file it owns alone (no new backup), and deletes
	// one that's no longer allowed.
	writeRepoFile(t, filepath.Join(repo, guest.AllowFile), ".config/fish\n!.config/fish/conf.d/grc.fish\n")
	commitAll(t, repo)
	out.Reset()
	opts.Stamp = "STAMP2"
	if err := pushGuest(repo, r, opts, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got := readHome(t, home, ".config/starship.toml"); got != "(missing)" {
		t.Errorf("starship.toml no longer allowed but still there: %q", got)
	}
	if got := readHome(t, home, ".config/starship.toml.dotgenie-bak.STAMP"); got != "theirs\n" {
		t.Errorf("the first backup was touched: %q", got)
	}
	if got := readHome(t, home, ".config/fish/config.fish.dotgenie-bak.STAMP2"); got != "(missing)" {
		t.Errorf("a file dotgenie owns was backed up")
	}
}

func TestPushGuestDryRunChangesNothing(t *testing.T) {
	repo := guestRepo(t)
	home := t.TempDir()
	writeRepoFile(t, filepath.Join(home, ".config/starship.toml"), "theirs\n")
	var out bytes.Buffer
	if err := pushGuest(repo, localRemote{home: home}, pushGuestOpts{DryRun: true, Tools: true, Stamp: "S"}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	entries, _ := os.ReadDir(filepath.Join(home, ".config"))
	if len(entries) != 1 || readHome(t, home, ".config/starship.toml") != "theirs\n" {
		t.Errorf("dry run changed the home: %v", entries)
	}
	for _, want := range []string{"Would send 5 files", "Would move 1 existing files", "replace ~/.config/starship.toml", "new     ~/.local/bin/hello", "Would install mise"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestPushGuestManifestCantDeleteOutsideIt(t *testing.T) {
	repo := guestRepo(t)
	home := t.TempDir()
	writeRepoFile(t, filepath.Join(home, ".bashrc"), "theirs\n")
	writeRepoFile(t, filepath.Join(home, guest.ManifestPath), ".bashrc-not\n../outside\n")
	outside := filepath.Join(filepath.Dir(home), "outside")
	writeRepoFile(t, outside, "x")
	if err := pushGuest(repo, localRemote{home: home}, pushGuestOpts{Stamp: "S"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error("a ../ entry in the remote manifest deleted a file outside home")
	}
	if readHome(t, home, ".bashrc") != "theirs\n" {
		t.Error(".bashrc touched")
	}
}

// A file dotgenie owns that has become a symlink on the remote is replaced,
// not written through: the target outside home keeps its content.
func TestPushGuestDoesntWriteThroughSymlinks(t *testing.T) {
	repo := guestRepo(t)
	home := t.TempDir()
	r := localRemote{home: home}
	if err := pushGuest(repo, r, pushGuestOpts{Stamp: "S"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "precious")
	writeRepoFile(t, outside, "precious\n")
	owned := filepath.Join(home, ".config/fish/config.fish")
	if err := os.Remove(owned); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, owned); err != nil {
		t.Fatal(err)
	}
	if err := pushGuest(repo, r, pushGuestOpts{Stamp: "S2"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got := readHome(t, filepath.Dir(outside), "precious"); got != "precious\n" {
		t.Errorf("wrote through a symlink: %q", got)
	}
	if got := readHome(t, home, ".config/fish/config.fish"); got != "fish\n" {
		t.Errorf("config.fish: %q", got)
	}
}

func TestGuestTarHasNoDirectories(t *testing.T) {
	b, err := guestTar([]guest.File{{Path: ".config/a/b", Content: []byte("x")}, {Path: ".config/l", Link: "a"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(bytes.NewReader(b))
	var names []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeDir {
			t.Errorf("directory entry %s", h.Name)
		}
		names = append(names, h.Name)
	}
	if strings.Join(names, ",") != ".config/a/b,.config/l,"+guest.ManifestPath {
		t.Errorf("entries: %v", names)
	}
}

func TestCheckGuestHost(t *testing.T) {
	for _, ok := range []string{"s1-box", "me@box.example.com", "box"} {
		if err := checkGuestHost(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "-oProxyCommand=x", "box:/tmp", "a b", "x'y"} {
		if checkGuestHost(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestGuestScriptsHaveNoSingleQuotes(t *testing.T) {
	for _, s := range []string{guestCheckScript, guestReadManifest, guestExistsScript, guestBackupScript, guestRemoveScript, guestExtractScript, guestToolsScript} {
		if strings.Contains(s, "'") {
			t.Errorf("script would break sh -c '...': %s", s)
		}
	}
}

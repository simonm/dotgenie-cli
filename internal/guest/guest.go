// Package guest selects what goes to a guest host: a machine you log in to
// but don't own. A guest gets real files, not symlinks into a repo: the
// paths the allowlist takes from the common layer, then the guest layer on
// top. Only what's committed goes, so ignored machine state that lives in a
// layer directory (fish_variables, local settings) never leaves.
package guest

import (
	"archive/tar"
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"sort"
	"strings"
)

const (
	// AllowFile lists what the guest takes from common/home, one path per
	// line relative to common/home; a line starting with ! excludes.
	AllowFile = "dotfiles/guest/allow"
	// CommonHome and GuestHome are the layer directories a guest draws on.
	CommonHome = "dotfiles/common/home"
	GuestHome  = "dotfiles/guest/home"
	// ManifestPath is where the remote keeps the list of files the last push
	// put there, relative to the remote home.
	ManifestPath = ".local/state/dotgenie/guest-manifest"
)

// Rules is a parsed allowlist.
type Rules struct {
	Allow []string
	Deny  []string
}

// ParseAllow reads an allowlist. Blank lines and # comments are skipped;
// a trailing / is ignored. Every path must be relative and stay inside home.
func ParseAllow(r io.Reader) (Rules, error) {
	var rules Rules
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		deny := strings.HasPrefix(line, "!")
		p := strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(line, "!")), "/")
		if !SafeRel(p) {
			return Rules{}, fmt.Errorf("line %d: %q isn't a path inside home", n, line)
		}
		if deny {
			rules.Deny = append(rules.Deny, p)
		} else {
			rules.Allow = append(rules.Allow, p)
		}
	}
	return rules, sc.Err()
}

// Allowed reports whether a path under common/home goes to the guest: some
// allow rule covers it and no deny rule does. A rule covers the path itself
// and everything under it.
func (r Rules) Allowed(p string) bool {
	covers := func(rule string) bool { return p == rule || strings.HasPrefix(p, rule+"/") }
	allowed := false
	for _, a := range r.Allow {
		if covers(a) {
			allowed = true
			break
		}
	}
	if !allowed {
		return false
	}
	for _, d := range r.Deny {
		if covers(d) {
			return false
		}
	}
	return true
}

// SafeRel reports whether p is a clean relative path that stays inside the
// directory it's relative to.
func SafeRel(p string) bool {
	return p != "" && p != "." && !path.IsAbs(p) && path.Clean(p) == p &&
		p != ".." && !strings.HasPrefix(p, "../")
}

// File is one file for the guest, at Path relative to the remote home.
type File struct {
	Path    string
	Mode    int64  // permission bits
	Link    string // symlink target, if the repo holds a symlink
	Content []byte
}

// Select reads a tar of the repo (git archive) and returns the guest's
// files, sorted by path: allowed files from common/home, then everything
// in guest/home, which replaces a common file at the same path.
func Select(archive io.Reader) ([]File, error) {
	tr := tar.NewReader(archive)
	common := map[string]File{}
	guestFiles := map[string]File{}
	var allow []byte
	haveAllow := false
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading the repo archive: %w", err)
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeSymlink {
			continue
		}
		name := strings.TrimPrefix(h.Name, "./")
		if name == AllowFile {
			if allow, err = io.ReadAll(tr); err != nil {
				return nil, err
			}
			haveAllow = true
			continue
		}
		var into map[string]File
		var rel string
		switch {
		case strings.HasPrefix(name, CommonHome+"/"):
			into, rel = common, strings.TrimPrefix(name, CommonHome+"/")
		case strings.HasPrefix(name, GuestHome+"/"):
			into, rel = guestFiles, strings.TrimPrefix(name, GuestHome+"/")
		default:
			continue
		}
		if path.Base(rel) == ".gitkeep" || !SafeRel(rel) {
			continue
		}
		f := File{Path: rel, Mode: h.Mode & 0o777}
		if h.Typeflag == tar.TypeSymlink {
			f.Link = h.Linkname
		} else if f.Content, err = io.ReadAll(tr); err != nil {
			return nil, err
		}
		into[rel] = f
	}
	if !haveAllow {
		return nil, fmt.Errorf("no %s committed: it lists what the guest takes from common", AllowFile)
	}
	rules, err := ParseAllow(bytes.NewReader(allow))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", AllowFile, err)
	}
	out := map[string]File{}
	for p, f := range common {
		if rules.Allowed(p) {
			out[p] = f
		}
	}
	for p, f := range guestFiles {
		out[p] = f
	}
	files := make([]File, 0, len(out))
	for _, f := range out {
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

// Archive returns `git archive HEAD dotfiles` for the repo: the committed
// layers, whatever the working tree holds.
func Archive(repoDir string) ([]byte, error) {
	cmd := exec.Command("git", "archive", "--format=tar", "HEAD", "dotfiles")
	cmd.Dir = repoDir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git archive: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// ParseManifest reads a manifest, keeping only safe relative paths: it
// comes from the remote, and its entries get deleted.
func ParseManifest(s string) []string {
	var paths []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || !SafeRel(line) || line == ManifestPath {
			continue
		}
		paths = append(paths, line)
	}
	return paths
}

// FormatManifest writes the manifest for a set of files.
func FormatManifest(files []File) string {
	var b strings.Builder
	b.WriteString("# Files dotgenie push-guest put here. The next push deletes any that\n")
	b.WriteString("# are no longer sent; nothing else is touched.\n")
	for _, f := range files {
		b.WriteString(f.Path + "\n")
	}
	return b.String()
}

// Stale returns the paths in old that aren't in files: what the last push
// put on the remote and this one no longer sends.
func Stale(old []string, files []File) []string {
	keep := map[string]bool{}
	for _, f := range files {
		keep[f.Path] = true
	}
	var stale []string
	for _, p := range old {
		if !keep[p] {
			stale = append(stale, p)
		}
	}
	sort.Strings(stale)
	return stale
}

// New returns the paths in files that aren't in old: files this push puts
// on the remote for the first time, which may overwrite something
// dotgenie doesn't own there.
func New(old []string, files []File) []string {
	had := map[string]bool{}
	for _, p := range old {
		had[p] = true
	}
	var fresh []string
	for _, f := range files {
		if !had[f.Path] {
			fresh = append(fresh, f.Path)
		}
	}
	return fresh
}

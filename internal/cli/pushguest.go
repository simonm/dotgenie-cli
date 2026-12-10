package cli

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/simonm/dotgenie/internal/config"
	"github.com/simonm/dotgenie/internal/guest"
	"github.com/spf13/cobra"
)

var (
	pushGuestDryRun  bool
	pushGuestNoTools bool
)

var pushGuestCmd = &cobra.Command{
	Use:   "push-guest <ssh-host>",
	Short: "Copy a cut-down environment to a host you don't own",
	Long: `Copy a cut-down environment to a guest host: a machine you log in to but
don't own. The host is anything ssh accepts (a name from ~/.ssh/config, or
user@host); it's never written to the repo.

What goes:
  - the paths dotfiles/guest/allow takes from the common layer
    (one per line, relative to common/home; "!path" excludes)
  - everything in the guest layer (dotfiles/guest/home), which wins over
    common at the same path; put its mise tools in
    guest/home/.config/mise/conf.d/20-system.toml

Only committed files go, as real files: the guest has no clone, no
credentials, and edits made there don't come back. Uncommitted changes are
left out, and so is anything git ignores.

The remote keeps a list of what was pushed (~/` + guest.ManifestPath + `).
A file the push would overwrite that isn't on that list is moved aside as
<file>.dotgenie-bak.<time> first. Files on the list that are no longer sent
are deleted; nothing else is. Then mise is installed if missing (no sudo)
and 'mise install' fetches the guest's tools. Needs ssh, and tar on the
remote.`,
	Args: cobra.ExactArgs(1),
	RunE: runPushGuest,
}

func init() {
	f := pushGuestCmd.Flags()
	f.BoolVarP(&pushGuestDryRun, "dry-run", "n", false, "Show what would be copied, moved aside and deleted; change nothing")
	f.BoolVar(&pushGuestNoTools, "no-tools", false, "Copy files only; don't install mise or the tools")
}

func runPushGuest(cmd *cobra.Command, args []string) error {
	host := args[0]
	if err := checkGuestHost(host); err != nil {
		return err
	}
	paths := config.DefaultPaths()
	if dotfilesDir != "" {
		paths.DotfilesDir = dotfilesDir
	}
	opts := pushGuestOpts{DryRun: pushGuestDryRun, Tools: !pushGuestNoTools, Stamp: time.Now().Format("2006-01-02-150405")}
	return pushGuest(paths.DotfilesDir, sshRemote{host: host}, opts, os.Stdout)
}

// checkGuestHost refuses what ssh would read as something other
// than a host: an option, or a host:path.
func checkGuestHost(host string) error {
	if host == "" || strings.HasPrefix(host, "-") || strings.ContainsAny(host, ":/ \t'\"") {
		return fmt.Errorf("%q isn't an ssh host name", host)
	}
	return nil
}

type pushGuestOpts struct {
	DryRun bool
	Tools  bool
	Stamp  string // goes in backup names
}

// remote is a guest host: scripts run with the remote home as the current
// directory. stdin may be binary (a tar archive).
type remote interface {
	Name() string
	Run(script string, stdin []byte, stdout io.Writer) error
}

// Remote scripts. They run under sh -c inside single quotes, so they must
// not contain a single quote. Paths come one per line on stdin, except for
// guestExtractScript, which reads a tar archive.
const (
	guestCheckScript  = `command -v tar >/dev/null 2>&1 || { echo "tar is not installed on the remote" >&2; exit 3; }`
	guestReadManifest = `cat "$HOME/` + guest.ManifestPath + `" 2>/dev/null || true`
	guestExistsScript = `cd "$HOME" && while IFS= read -r f; do if [ -e "$f" ] || [ -L "$f" ]; then printf "%s\n" "$f"; fi; done`
	guestBackupScript = `cd "$HOME" && while IFS= read -r f; do mv -- "$f" "$f.dotgenie-bak.STAMP" || exit 1; done`
	guestRemoveScript = `cd "$HOME" && while IFS= read -r f; do rm -f -- "$f"; done`
	// The archive holds only files and symlinks, no directory entries, so
	// tar never changes an existing directory's mode or times (~, ~/.config);
	// it creates missing parents with the remote's umask. tar replaces an
	// existing file or symlink rather than writing through it (tested with
	// GNU tar). BSD tar refuses to extract through a symlinked parent
	// directory by default, so on a macOS guest a symlinked ~/.config fails
	// the push rather than being followed.
	guestExtractScript = `cd "$HOME" && tar -xf -`
	guestToolsScript   = `cd "$HOME" && if ! command -v mise >/dev/null 2>&1 && [ ! -x "$HOME/.local/bin/mise" ]; then curl -fsSL https://mise.run | sh || exit 1; fi; M=$(command -v mise 2>/dev/null || echo "$HOME/.local/bin/mise"); MISE_YES=1 "$M" install`
)

func pushGuest(repoDir string, r remote, o pushGuestOpts, out io.Writer) error {
	archive, err := guest.Archive(repoDir)
	if err != nil {
		return err
	}
	files, err := guest.Select(bytes.NewReader(archive))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("nothing to send: %s takes nothing from common and %s is empty", guest.AllowFile, guest.GuestHome)
	}
	if dirty, _ := git(repoDir, "status", "--porcelain", "--", guest.CommonHome, "dotfiles/guest"); dirty != "" {
		_, _ = fmt.Fprintln(out, "Note: uncommitted changes in common or guest aren't sent; commit them to include them.")
	}

	_, _ = fmt.Fprintf(out, "--- Guest: %s ---\n", r.Name())
	if err := r.Run(guestCheckScript, nil, io.Discard); err != nil {
		return fmt.Errorf("checking %s: %w", r.Name(), err)
	}
	var buf bytes.Buffer
	if err := r.Run(guestReadManifest, nil, &buf); err != nil {
		return fmt.Errorf("reading the manifest on %s: %w", r.Name(), err)
	}
	old := guest.ParseManifest(buf.String())
	// Which of the files are already there: the ones dotgenie didn't put
	// there get moved aside, and a dry run says which it would replace.
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	buf.Reset()
	if err := r.Run(guestExistsScript, []byte(lines(paths)), &buf); err != nil {
		return fmt.Errorf("checking for existing files on %s: %w", r.Name(), err)
	}
	exists := map[string]bool{}
	for _, p := range guest.ParseManifest(buf.String()) {
		exists[p] = true
	}
	var clash []string
	for _, p := range guest.New(old, files) {
		if exists[p] {
			clash = append(clash, p)
		}
	}
	stale := guest.Stale(old, files)
	pack, err := guestTar(files, time.Now())
	if err != nil {
		return err
	}

	verb := func(now, would string) string {
		if o.DryRun {
			return would
		}
		return now
	}
	_, _ = fmt.Fprintf(out, "%s %d files\n", verb("Sending", "Would send"), len(files))
	if len(clash) > 0 {
		_, _ = fmt.Fprintf(out, "%s %d existing files dotgenie didn't put there to <file>.dotgenie-bak.%s:\n", verb("Moving", "Would move"), len(clash), o.Stamp)
		const show = 5
		for i, p := range clash {
			if i == show {
				_, _ = fmt.Fprintf(out, "  ... and %d more\n", len(clash)-show)
				break
			}
			_, _ = fmt.Fprintf(out, "  ~/%s\n", p)
		}
	}

	if o.DryRun {
		for _, f := range files {
			state := "new"
			if exists[f.Path] {
				state = "replace"
			}
			_, _ = fmt.Fprintf(out, "  %-7s ~/%s\n", state, f.Path)
		}
		for _, p := range stale {
			_, _ = fmt.Fprintf(out, "  Would delete ~/%s (sent before, not any more)\n", p)
		}
		if o.Tools {
			_, _ = fmt.Fprintln(out, "Would install mise if missing, then run 'mise install'")
		}
		return nil
	}

	if len(clash) > 0 {
		if err := r.Run(strings.ReplaceAll(guestBackupScript, "STAMP", o.Stamp), []byte(lines(clash)), out); err != nil {
			return fmt.Errorf("moving existing files aside on %s: %w", r.Name(), err)
		}
	}
	if err := r.Run(guestExtractScript, pack, out); err != nil {
		return fmt.Errorf("unpacking the files on %s: %w", r.Name(), err)
	}
	if len(stale) > 0 {
		for _, p := range stale {
			_, _ = fmt.Fprintf(out, "  Deleting ~/%s (sent before, not any more)\n", p)
		}
		if err := r.Run(guestRemoveScript, []byte(lines(stale)), out); err != nil {
			return fmt.Errorf("deleting old files on %s: %w", r.Name(), err)
		}
	}
	if o.Tools {
		_, _ = fmt.Fprintln(out, "--- Tools ---")
		if err := r.Run(guestToolsScript, nil, out); err != nil {
			return fmt.Errorf("installing tools on %s: %w", r.Name(), err)
		}
	}
	_, _ = fmt.Fprintln(out, "\nGuest up to date")
	return nil
}

// guestTar packs the files and the manifest as they'll sit in the remote
// home. It holds regular files and symlinks only: no directory entries, so
// extracting it leaves existing directories' modes and times alone.
func guestTar(files []guest.File, now time.Time) ([]byte, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	add := func(h *tar.Header, body []byte) error {
		h.ModTime = now
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		_, err := tw.Write(body)
		return err
	}
	for _, f := range files {
		if f.Link != "" {
			if err := add(&tar.Header{Typeflag: tar.TypeSymlink, Name: f.Path, Linkname: f.Link, Mode: 0o777}, nil); err != nil {
				return nil, err
			}
			continue
		}
		mode := f.Mode
		if mode == 0 {
			mode = 0o644
		}
		if err := add(&tar.Header{Typeflag: tar.TypeReg, Name: f.Path, Mode: mode, Size: int64(len(f.Content))}, f.Content); err != nil {
			return nil, err
		}
	}
	manifest := []byte(guest.FormatManifest(files))
	if err := add(&tar.Header{Typeflag: tar.TypeReg, Name: guest.ManifestPath, Mode: 0o644, Size: int64(len(manifest))}, manifest); err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func lines(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	return strings.Join(paths, "\n") + "\n"
}

// sshRemote is a guest reached with ssh.
type sshRemote struct{ host string }

func (s sshRemote) Name() string { return s.host }

func (s sshRemote) Run(script string, stdin []byte, stdout io.Writer) error {
	if strings.Contains(script, "'") {
		return fmt.Errorf("internal: remote script contains a single quote")
	}
	// The remote login shell may be fish; sh -c '...' reads the same in fish
	// and in POSIX shells.
	// -T: never ask for a terminal. stdin is the payload, not a tty, so an
	// ssh_config "RequestTTY yes" would only print "Pseudo-terminal will not
	// be allocated" on every call.
	cmd := exec.Command("ssh", "-T", s.host, "sh -c '"+script+"'")
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stdout = stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

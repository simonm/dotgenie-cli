package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
and 'mise install' fetches the guest's tools. Needs ssh and rsync, and
rsync on the remote.`,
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

// checkGuestHost refuses what ssh or rsync would read as something other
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
// directory, and Sync copies a local directory into that home.
type remote interface {
	Name() string
	Run(script, stdin string, stdout io.Writer) error
	Sync(dir string, dryRun bool, stdout io.Writer) error
}

// Remote scripts. They run under sh -c inside single quotes, so they must
// not contain a single quote. Paths come one per line on stdin.
const (
	guestCheckScript  = `command -v rsync >/dev/null 2>&1 || { echo "rsync is not installed on the remote" >&2; exit 3; }`
	guestReadManifest = `cat "$HOME/` + guest.ManifestPath + `" 2>/dev/null || true`
	guestExistsScript = `cd "$HOME" && while IFS= read -r f; do if [ -e "$f" ] || [ -L "$f" ]; then printf "%s\n" "$f"; fi; done`
	guestBackupScript = `cd "$HOME" && while IFS= read -r f; do mv -- "$f" "$f.dotgenie-bak.STAMP" || exit 1; done`
	guestRemoveScript = `cd "$HOME" && while IFS= read -r f; do rm -f -- "$f"; done`
	guestToolsScript  = `cd "$HOME" && if ! command -v mise >/dev/null 2>&1 && [ ! -x "$HOME/.local/bin/mise" ]; then curl -fsSL https://mise.run | sh || exit 1; fi; M=$(command -v mise 2>/dev/null || echo "$HOME/.local/bin/mise"); MISE_YES=1 "$M" install`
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
	if err := r.Run(guestCheckScript, "", io.Discard); err != nil {
		return fmt.Errorf("checking %s: %w", r.Name(), err)
	}
	var buf bytes.Buffer
	if err := r.Run(guestReadManifest, "", &buf); err != nil {
		return fmt.Errorf("reading the manifest on %s: %w", r.Name(), err)
	}
	old := guest.ParseManifest(buf.String())
	buf.Reset()
	if err := r.Run(guestExistsScript, lines(guest.New(old, files)), &buf); err != nil {
		return fmt.Errorf("checking for existing files on %s: %w", r.Name(), err)
	}
	clash := guest.ParseManifest(buf.String())
	stale := guest.Stale(old, files)

	stage, err := os.MkdirTemp("", "dotgenie-guest-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	if err := writeGuestStage(stage, files); err != nil {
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
		if err := r.Sync(stage, true, out); err != nil {
			return err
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
		if err := r.Run(strings.ReplaceAll(guestBackupScript, "STAMP", o.Stamp), lines(clash), out); err != nil {
			return fmt.Errorf("moving existing files aside on %s: %w", r.Name(), err)
		}
	}
	if err := r.Sync(stage, false, out); err != nil {
		return err
	}
	if len(stale) > 0 {
		for _, p := range stale {
			_, _ = fmt.Fprintf(out, "  Deleting ~/%s (sent before, not any more)\n", p)
		}
		if err := r.Run(guestRemoveScript, lines(stale), out); err != nil {
			return fmt.Errorf("deleting old files on %s: %w", r.Name(), err)
		}
	}
	if o.Tools {
		_, _ = fmt.Fprintln(out, "--- Tools ---")
		if err := r.Run(guestToolsScript, "", out); err != nil {
			return fmt.Errorf("installing tools on %s: %w", r.Name(), err)
		}
	}
	_, _ = fmt.Fprintln(out, "\nGuest up to date")
	return nil
}

// writeGuestStage lays the files out under dir as they'll sit in the remote
// home, with the manifest.
func writeGuestStage(dir string, files []guest.File) error {
	for _, f := range files {
		dst := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if f.Link != "" {
			if err := os.Symlink(f.Link, dst); err != nil {
				return err
			}
			continue
		}
		mode := os.FileMode(f.Mode)
		if mode == 0 {
			mode = 0o644
		}
		if err := os.WriteFile(dst, f.Content, mode); err != nil {
			return err
		}
		if err := os.Chmod(dst, mode); err != nil { // WriteFile's mode is cut by the umask
			return err
		}
	}
	manifest := filepath.Join(dir, filepath.FromSlash(guest.ManifestPath))
	if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
		return err
	}
	return os.WriteFile(manifest, []byte(guest.FormatManifest(files)), 0o644)
}

func lines(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	return strings.Join(paths, "\n") + "\n"
}

// sshRemote is a guest reached with ssh and rsync.
type sshRemote struct{ host string }

func (s sshRemote) Name() string { return s.host }

func (s sshRemote) Run(script, stdin string, stdout io.Writer) error {
	if strings.Contains(script, "'") {
		return fmt.Errorf("internal: remote script contains a single quote")
	}
	// The remote login shell may be fish; sh -c '...' reads the same in fish
	// and in POSIX shells.
	cmd := exec.Command("ssh", s.host, "sh -c '"+script+"'")
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Stdout = stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (s sshRemote) Sync(dir string, dryRun bool, stdout io.Writer) error {
	return rsyncTo(dir, s.host+":", dryRun, stdout)
}

// rsyncTo copies dir's contents into dest. Never --delete: dest is a home
// directory, and only the manifest says what dotgenie may remove. No -p
// either: it would copy the staging directories' modes onto the remote's
// existing ones (~/.config, ~/.local, even ~ itself). -E keeps the exec
// bit on files; -O leaves directory times alone.
func rsyncTo(dir, dest string, dryRun bool, stdout io.Writer) error {
	args := []string{"-rltOE", "--itemize-changes"}
	if dryRun {
		args = append(args, "--dry-run")
	}
	args = append(args, dir+string(filepath.Separator), dest)
	cmd := exec.Command("rsync", args...)
	cmd.Stdout = stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("rsync to %s: %w", dest, err)
	}
	return nil
}

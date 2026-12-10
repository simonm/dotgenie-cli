package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/simonm/dotgenie/internal/config"
	"github.com/simonm/dotgenie/internal/dotfiles"
)

// miseFragments returns the mise config fragments that apply on this
// machine, keyed by name, each the path in the layer that wins: a later
// layer's fragment replaces an earlier one of the same name, exactly as the
// link does. names lists them in the order mise loads them.
func miseFragments(dotfilesDir string, cfg *config.Config) (names []string, byName map[string]string) {
	byName = map[string]string{}
	mgr := dotfiles.NewManager(dotfilesDir, "", cfg.SystemType, cfg.Hostname)
	for _, l := range mgr.Layers() {
		for i, p := range l.MiseFragments() {
			if _, seen := byName[l.Mise[i]]; !seen {
				names = append(names, l.Mise[i])
			}
			byName[l.Mise[i]] = p
		}
	}
	sort.Strings(names)
	return names, byName
}

// applyPackagesViaBootstrap installs the system packages and mise tools the
// layers declare, by running `mise bootstrap --only packages,tools`. Each
// layer keeps its mise config as fragments in .config/mise/conf.d, which
// sync has just linked into ~/.config/mise/conf.d, so mise reads exactly
// what applies on this machine without any flags from dotgenie, and so does
// every other mise command and the shell.
func applyPackagesViaBootstrap(paths config.Paths, cfg *config.Config, dryRun, verbose bool) error {
	fmt.Println("\n--- Packages ---")

	names, byName := miseFragments(paths.DotfilesDir, cfg)
	if len(names) == 0 {
		fmt.Printf("  No mise config in any layer (dotfiles/<layer>/%s/*.toml), skipping packages\n", dotfiles.MiseConfDir)
		printOldMiseLayoutHint(paths.DotfilesDir)
		return nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("finding home directory: %w", err)
	}
	confD := filepath.Join(home, strings.TrimPrefix(dotfiles.MiseConfDir, "home/"))
	for _, n := range names {
		fmt.Printf("  %s\n", relPath(paths.DotfilesDir, byName[n]))
		if dryRun {
			continue
		}
		if dest, err := os.Readlink(filepath.Join(confD, n)); err != nil || dest != byName[n] {
			fmt.Printf("  Warning: %s isn't linked to it, so mise won't read it\n", filepath.Join(confD, n))
		}
	}
	if warning := globalToolsWarning(filepath.Join(filepath.Dir(confD), "config.toml")); warning != "" {
		fmt.Println("  Note: " + warning)
	}

	if err := installMise(dryRun); err != nil {
		return fmt.Errorf("installing mise: %w", err)
	}
	miseBin := findMiseBin()
	if miseBin == "" {
		if !dryRun {
			return fmt.Errorf("mise binary not found after install")
		}
		miseBin = "mise"
	} else if err := checkMiseVersion(miseBin); err != nil {
		return err
	}

	args := []string{"bootstrap", "--only", "packages,tools"}
	if dryRun {
		args = append(args, "--dry-run")
	}
	if verbose {
		args = append(args, "--verbose")
	}
	fmt.Printf("  Running: %s %s\n", miseBin, strings.Join(args, " "))

	cmd := exec.Command(miseBin, args...)
	cmd.Dir = home // not inside a project whose mise.toml would add to the config
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("mise bootstrap: %w", err)
	}
	return nil
}

// globalToolsWarning notes a [tools] table in ~/.config/mise/config.toml.
// mise reads that file after conf.d, so its entries override the layers', and
// `mise use -g` writes there, so tools added that way live outside the repo.
func globalToolsWarning(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "[tools]" {
			return fmt.Sprintf("%s has [tools]; they override the layers and aren't in the repo (move them into a layer's fragment)", path)
		}
	}
	return ""
}

// printOldMiseLayoutHint explains the move when the repo still has the old
// layouts: packages/*.yml (before 3.0) or mise/mise.<layer>.toml (3.0).
func printOldMiseLayoutHint(dotfilesDir string) {
	old, _ := filepath.Glob(filepath.Join(dotfilesDir, "mise", "mise*.toml"))
	yml, _ := filepath.Glob(filepath.Join(dotfilesDir, "packages", "*.yml"))
	if len(old) == 0 && len(yml) == 0 {
		return
	}
	fmt.Println()
	fmt.Println("  Packages now live in each layer as mise conf.d fragments:")
	fmt.Printf("    dotfiles/common/%s/10-common.toml\n", dotfiles.MiseConfDir)
	fmt.Printf("    dotfiles/<system_type>/%s/20-system.toml\n", dotfiles.MiseConfDir)
	fmt.Printf("    dotfiles/hosts/<hostname>/%s/30-host.toml\n", dotfiles.MiseConfDir)
	if len(old) > 0 {
		fmt.Println("  Move mise/mise.toml, mise/mise.<system_type>.toml and mise/mise.<hostname>.toml there")
		fmt.Println("  (git mv keeps their history); they're no longer read.")
	}
	if len(yml) > 0 {
		fmt.Println("  packages/*.yml is no longer read: convert it to [bootstrap.packages] and")
		fmt.Println("  [tools] (see the README's Package Management section).")
	}
}

func relPath(base, path string) string {
	if rel, err := filepath.Rel(base, path); err == nil {
		return rel
	}
	return path
}

package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/simonm/dotgenie/internal/config"
	"github.com/simonm/dotgenie/internal/dotfiles"
	"github.com/spf13/cobra"
)

const currentRepoVersion = 7

var newCmd = &cobra.Command{
	Use:   "new",
	Short: "Create a new dotfiles repository",
	Long: `Create a new dotfiles repository with the recommended structure.

This creates a starter dotfiles repo with:
  - Directory structure (common/, workstation/, hosts/<hostname>/)
  - Starter mise config in each layer (.config/mise/conf.d/*.toml) for
    system packages and dev tools
  - Initial config.yml

After running this, you can:
  1. Add your dotfiles with 'dotgenie adopt'
  2. Edit the mise fragments to declare your packages and tools
  3. Run 'dotgenie sync' to link and install

Example:
  dotgenie new                      # Create at ~/.dotfiles
  dotgenie new --dotfiles ~/dots    # Create at custom location`,
	RunE: runNew,
}

func runNew(cmd *cobra.Command, args []string) error {
	paths := config.DefaultPaths()
	if dotfilesDir != "" {
		paths.DotfilesDir = dotfilesDir
	}

	// Check if already exists
	if _, err := os.Stat(paths.DotfilesDir); err == nil {
		return fmt.Errorf("directory already exists: %s\nRemove it first or use --dotfiles to specify a different location", paths.DotfilesDir)
	}

	fmt.Printf("Creating new dotfiles repository at %s\n\n", paths.DotfilesDir)

	// Detect system
	cfg := config.NewFromDetection()

	// Create directory structure
	dirs := []string{"dotfiles/common/home/.config"}
	for _, t := range config.SystemTypes {
		dirs = append(dirs, "dotfiles/"+t+"/home/.config")
	}
	dirs = append(dirs,
		fmt.Sprintf("dotfiles/hosts/%s/home/.config", cfg.Hostname),
		fmt.Sprintf("dotfiles/hosts/%s/etc", cfg.Hostname),
	)

	for _, dir := range dirs {
		fullPath := filepath.Join(paths.DotfilesDir, dir)
		if err := os.MkdirAll(fullPath, 0755); err != nil {
			return fmt.Errorf("creating directory %s: %w", dir, err)
		}
	}
	fmt.Println("✓ Created directory structure")

	// Create starter mise.toml
	if err := createMiseTemplate(paths.DotfilesDir, cfg); err != nil {
		return err
	}
	fmt.Println("✓ Created mise config (conf.d fragments) in each layer")

	// Create shared config (committed to repo)
	cfg.RepoVersion = currentRepoVersion
	if cfg.GitAuthor = gitIdentity(paths.DotfilesDir); cfg.GitAuthor == "" {
		fmt.Println("No git identity on this machine; dotgenie needs one for its commits.")
		cfg.GitAuthor = askAuthor()
	}
	configPath := filepath.Join(paths.DotfilesDir, "config.yml")
	if err := cfg.SaveShared(configPath); err != nil {
		return fmt.Errorf("saving config: %w", err)
	}
	fmt.Println("✓ Created config.yml")

	// Create local config (gitignored, machine-specific)
	localConfigPath := filepath.Join(paths.DotfilesDir, "config.local.yml")
	if err := cfg.SaveLocal(localConfigPath); err != nil {
		return fmt.Errorf("saving local config: %w", err)
	}
	fmt.Println("✓ Created config.local.yml")

	// Create .gitignore
	if err := createGitignore(paths.DotfilesDir); err != nil {
		return err
	}
	fmt.Println("✓ Created .gitignore")

	// Create README
	if err := createReadme(paths.DotfilesDir, cfg); err != nil {
		return err
	}
	fmt.Println("✓ Created README.md")

	// Initialize git repo
	gitCmd := execCommand("git", "init")
	gitCmd.Dir = paths.DotfilesDir
	if err := gitCmd.Run(); err != nil {
		fmt.Printf("Warning: git init failed: %v\n", err)
	} else {
		// Set pull strategy to merge (avoids warning on first pull)
		pullCfg := execCommand("git", "config", "pull.rebase", "false")
		pullCfg.Dir = paths.DotfilesDir
		_ = pullCfg.Run()
		fmt.Println("✓ Initialized git repository")
	}

	fmt.Printf("\n✓ Created new dotfiles repository!\n\n")
	fmt.Printf("Detected configuration:\n")
	fmt.Printf("  OS:          %s\n", cfg.OS)
	fmt.Printf("  System type: %s\n", cfg.SystemType)
	fmt.Printf("  Hostname:    %s\n", cfg.Hostname)

	fmt.Printf("\nNext steps:\n")
	fmt.Printf("  1. Add dotfiles:     dotgenie adopt ~/.config/nvim\n")
	fmt.Printf("  2. Edit packages:    $EDITOR %s/dotfiles/common/%s/10-common.toml\n", paths.DotfilesDir, dotfiles.MiseConfDir)
	fmt.Printf("                       (and 20-system.toml in each system type's layer)\n")
	fmt.Printf("  3. Link and install: dotgenie sync\n")
	fmt.Printf("  4. Push to GitHub:   cd %s && git remote add origin <url> && git push -u origin main\n", paths.DotfilesDir)

	return nil
}

// createMiseTemplate writes a starter mise config fragment into the common
// layer and each system type's layer. sync links them into
// ~/.config/mise/conf.d, where mise loads them in name order: 10-common.toml,
// then 20-system.toml, then a host's 30-host.toml if it has one. Rules:
//   - pacman:/apt:/dnf: are safe as flat strings; mise skips a manager that
//     isn't on the host.
//   - brew: MUST be gated with os = ["macos"] or mise installs Homebrew on
//     Linux.
func createMiseTemplate(dotfilesDir string, _ *config.Config) error {
	fragments := map[string]string{
		"common/10-common.toml": `# Packages and tools for every machine (the common layer).
#
# dotgenie links this into ~/.config/mise/conf.d. mise loads conf.d in name
# order, so the system type's 20-system.toml and a host's 30-host.toml
# (dotfiles/hosts/<hostname>/home/.config/mise/conf.d/) override it.

[bootstrap.packages]
"pacman:git"  = "latest"
"apt:git"     = "latest"
"dnf:git"     = "latest"

"pacman:fish" = "latest"
"apt:fish"    = "latest"
"dnf:fish"    = "latest"

[bootstrap.packages."brew:git"]
version = "latest"
os = ["macos"]

[bootstrap.packages."brew:fish"]
version = "latest"
os = ["macos"]

[tools]
neovim = "latest"
ripgrep = "latest"
fd = "latest"
fzf = "latest"
bat = "latest"
starship = "latest"
`,
		"workstation/20-system.toml": `# Workstations (system_type: workstation). Overrides 10-common.toml.

[bootstrap.packages]
# Build toolchain
"pacman:base-devel"      = "latest"
"apt:build-essential"    = "latest"
"dnf:@development-tools" = "latest"

# Terminal emulators (uncomment what you use)
# "pacman:kitty" = "latest"
# "apt:kitty"    = "latest"
# "dnf:kitty"    = "latest"
# "pacman:ghostty" = "latest"   # from chaotic-aur on Arch

# Browsers
# "pacman:firefox" = "latest"
# "apt:firefox"    = "latest"
# "dnf:firefox"    = "latest"

# macOS GUI apps need a brew cask plugin; see mise bootstrap docs.

[tools]
go = "latest"
rust = "latest"
node = "lts"
python = "latest"
lazygit = "latest"
yazi = "latest"
tmux = "latest"
`,
		"server/20-system.toml": `# Servers (system_type: server). Overrides 10-common.toml.

[bootstrap.packages]
"pacman:base-devel"      = "latest"
"apt:build-essential"    = "latest"
"dnf:@development-tools" = "latest"

# Useful server tools
# "pacman:fail2ban" = "latest"
# "apt:fail2ban"    = "latest"
# "dnf:fail2ban"    = "latest"

[tools]
tmux = "latest"
sops = "latest"
age = "latest"
`,
	}
	for rel, body := range fragments {
		layer, name := filepath.Split(rel)
		dir := filepath.Join(dotfilesDir, "dotfiles", layer, dotfiles.MiseConfDir)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0644); err != nil {
			return err
		}
	}
	return nil
}

func createGitignore(dotfilesDir string) error {
	gitignore := `# Machine-specific config (regenerated by dotgenie init/apply)
config.local.yml

# OS files
.DS_Store
Thumbs.db

# Editor
*.swp
*.swo
*~
.idea/
.vscode/
`
	return os.WriteFile(filepath.Join(dotfilesDir, ".gitignore"), []byte(gitignore), 0644)
}

func createReadme(dotfilesDir string, cfg *config.Config) error {
	readme := fmt.Sprintf(`# Dotfiles

Managed with [dotgenie](https://github.com/simonm/dotgenie-cli).

## Quick Start

%s%s%s

## Structure

%s%s%s

## Adding Dotfiles

%s%s%s

## Package Management

Packages and dev tools are declared in mise config fragments, one per
layer, under %s. dotgenie links them into ~/.config/mise/conf.d,
where mise loads them in name order, and runs ` + "`mise bootstrap`" + ` to
install them.

- %s - every machine
- %s - system_type: workstation
- %s - system_type: server
- %s - this host only (optional)

`, "```bash\n",
		`# Install dotgenie
curl -fsSL https://raw.githubusercontent.com/simonm/dotgenie-cli/main/install.sh | bash

# Clone, link and install
dotgenie init https://github.com/YOUR_USERNAME/dotfiles
dotgenie sync
`, "```\n",
		"```\n",
		`dotfiles/
├── common/home/        # All systems
├── workstation/home/   # Desktop/laptop
└── hosts/<hostname>/   # Host-specific
    ├── home/
    └── etc/
`, "```\n",
		"```bash\n",
		`dotgenie adopt ~/.config/nvim                    # Add to common
dotgenie adopt --scope workstation ~/.config/hypr  # Add to workstation
dotgenie adopt --scope host ~/.config/monitors.xml # Add to this host only
`, "```\n",
		"`dotfiles/<layer>/"+dotfiles.MiseConfDir+"/`",
		"`common/.../10-common.toml`",
		"`workstation/.../20-system.toml`",
		"`server/.../20-system.toml`",
		fmt.Sprintf("`hosts/%s/.../30-host.toml`", cfg.Hostname),
	)

	return os.WriteFile(filepath.Join(dotfilesDir, "README.md"), []byte(readme), 0644)
}

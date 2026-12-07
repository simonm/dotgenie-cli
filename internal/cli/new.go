package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/simonm/dotgenie/internal/config"
	"github.com/spf13/cobra"
)

const currentRepoVersion = 7

var newCmd = &cobra.Command{
	Use:   "new",
	Short: "Create a new dotfiles repository",
	Long: `Create a new dotfiles repository with the recommended structure.

This creates a starter dotfiles repo with:
  - Directory structure (common/, workstation/, hosts/<hostname>/)
  - A starter mise.toml for system packages and dev tools
  - Initial config.yml

After running this, you can:
  1. Add your dotfiles with 'dotgenie adopt'
  2. Edit mise.toml (and overlays) to declare your packages and tools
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
	fmt.Println("✓ Created mise.toml")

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
	fmt.Printf("  2. Edit packages:    $EDITOR %s/mise/mise.toml\n", paths.DotfilesDir)
	fmt.Printf("                       (see %s/mise/*.example for overlays)\n", paths.DotfilesDir)
	fmt.Printf("  3. Link and install: dotgenie sync\n")
	fmt.Printf("  4. Push to GitHub:   cd %s && git remote add origin <url> && git push -u origin main\n", paths.DotfilesDir)

	return nil
}

func createMiseTemplate(dotfilesDir string, _ *config.Config) error {
	miseDir := filepath.Join(dotfilesDir, "mise")
	if err := os.MkdirAll(miseDir, 0755); err != nil {
		return err
	}

	// Active base: loaded on every machine. Kept minimal; users add more
	// as they go. Rules:
	//   - pacman:/apt:/dnf: are safe as flat strings; mise auto-skips a
	//     manager that isn't on the host.
	//   - brew: MUST be gated with os = ["macos"] or mise installs
	//     Homebrew on Linux.
	base := `# dotgenie packages: base layer, loaded on every machine.
#
# Overlays:
#   mise.<system_type>.toml  - added via mise -E <system_type>
#   mise.<hostname>.toml     - added via mise -E <hostname>
#
# See the .example files in this directory for richer starter configs.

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
`
	if err := os.WriteFile(filepath.Join(miseDir, "mise.toml"), []byte(base), 0644); err != nil {
		return err
	}

	// Example overlay files. Not loaded until copied (dropping the
	// .example suffix); mise.<env>.toml is the pattern it looks for.
	examples := map[string]string{
		"mise.workstation.toml.example": `# Workstation overlay example.
# Copy to mise.workstation.toml to activate when system_type: workstation.
# Loaded on top of mise.toml.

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
		"mise.server.toml.example": `# Server overlay example.
# Copy to mise.server.toml to activate when system_type: server.
# Loaded on top of mise.toml.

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
		"mise.minimal.toml.example": `# Minimal overlay example.
# Copy to mise.minimal.toml to activate when system_type: minimal.
# Loaded on top of mise.toml. Use for work machines where you want little
# beyond common.

[tools]
tmux = "latest"
`,
		"mise.hostname.toml.example": `# Per-host overlay example.
# Rename to mise.<your-hostname>.toml to activate on that machine.
# Loaded on top of all other layers on the matching host.

[bootstrap.packages]
# "pacman:some-host-specific-tool" = "latest"

[tools]
# some-host-specific-tool = "latest"
`,
	}

	for name, body := range examples {
		if err := os.WriteFile(filepath.Join(miseDir, name), []byte(body), 0644); err != nil {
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

Packages and dev tools are declared in %s and overlay files. dotgenie
runs ` + "`mise bootstrap`" + ` to install them.

- %s - every machine
- %s - overlay for system_type: workstation
- %s - overlay for system_type: server
- %s - optional per-host overlay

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
		"`mise/`",
		"`mise/mise.toml`",
		"`mise/mise.workstation.toml`",
		"`mise/mise.server.toml`",
		fmt.Sprintf("`mise/mise.%s.toml`", cfg.Hostname),
	)

	return os.WriteFile(filepath.Join(dotfilesDir, "README.md"), []byte(readme), 0644)
}

# dotgenie

A fast, simple dotfiles manager written in Go.

## Features

- **Fast parallel symlinking** - Links hundreds of dotfiles in milliseconds
- **Layered configuration** - `common/` -> `workstation/` or `server/` -> `hosts/<hostname>/`
- **Multi-target support** - Manage `home/`, `etc/`, `var/`, `usr/` files
- **Direct symlinks** - Edit `~/.config/foo` and it edits your managed file
- **Package management** - A mise config fragment per layer, installed by `mise bootstrap`
- **Guest hosts** - Copy a cut-down environment to machines you don't own, with no clone or write-back
- **Cross-platform** - Linux (Arch, Ubuntu, Debian, Fedora) and macOS

## Installation

```bash
curl -fsSL https://raw.githubusercontent.com/simonm/dotgenie-cli/main/install.sh | bash
```

Or download from [releases](https://github.com/simonm/dotgenie-cli/releases).

### Dependencies

dotgenie requires `git` for repository operations. Packages and tools are installed by [mise](https://mise.jdx.dev)'s `bootstrap` subcommand, which drives the host package manager (pacman, apt, dnf, or brew) for system packages and mise itself for developer tools. Mise is auto-installed from `https://mise.run` if missing. Sync needs mise 2026.8.4 or later (the first that accepts `{ version, os }` tables in `[bootstrap.packages]`) and stops with an upgrade hint if it finds an older one. Missing tools are detected and offered for automatic installation.

## Quick Start

### New Setup (starting from scratch)

```bash
# Create a new dotfiles repository
dotgenie new

# Add your existing configs
dotgenie adopt ~/.config/nvim
dotgenie adopt ~/.bashrc

# Edit packages and dev tools to install
$EDITOR ~/.dotfiles/dotfiles/common/home/.config/mise/conf.d/10-common.toml

# Link dotfiles and install packages
dotgenie sync

# Push to GitHub (sync commits and pushes from then on)
cd ~/.dotfiles
git remote add origin https://github.com/YOU/dotfiles
git add -A && git commit -m "Initial dotfiles"
git push -u origin main
```

### Existing Setup (cloning your repo on a new machine)

```bash
# Clone and configure
dotgenie init https://github.com/YOU/dotfiles

# Link dotfiles and install packages
dotgenie sync
```

## Commands

| Command | Description |
|---------|-------------|
| `new` | Create a new dotfiles repository with starter structure |
| `init [repo]` | Clone existing dotfiles repo and configure |
| `status` | Show status of managed dotfiles |
| `adopt <path>` | Import existing configs into management |
| `forget <path>` | Remove configs from management |
| `sync` (or `apply`) | Commit, pull, push, link dotfiles, install changed packages |
| `push-guest <host>` | Copy the guest subset to a host you don't own, over ssh |
| `upgrade` | Upgrade dotgenie to the latest release |

### new

Create a new dotfiles repository with the recommended structure:

```bash
dotgenie new                      # Create at ~/.dotfiles
dotgenie new --dotfiles ~/dots    # Create at custom location
```

This creates:
- Directory structure for all layers
- Starter mise config in each layer (`.config/mise/conf.d/10-common.toml`, `20-system.toml`)
- README and .gitignore

### sync

The one command for keeping a machine up to date, both ways (`apply` is the same command):

1. Commit local changes. Your dotfiles are symlinks into the repo, so editing `~/.config/foo` edits the repo; the commit message names the machine.
2. Fetch, and rebase onto the remote if it has new commits.
3. Push local commits.
4. Link dotfiles from each layer. System files (`/etc`, `/var`, `/usr`) are offered with sudo.
5. Install packages the first time on a machine, and again whenever a mise fragment in one of its layers changes. The last install is recorded as `packages_hash` in `config.local.yml`.

```bash
dotgenie sync                     # Everything above
dotgenie sync --dry-run           # Show what would happen; change nothing
dotgenie sync --no-push           # Commit and pull, but don't push
dotgenie sync --offline           # No git: link and install from the local repo
dotgenie sync --packages          # Install packages even if unchanged
dotgenie sync --verbose           # Show all files being processed
```

If the rebase hits a conflict (the same file changed here and on another machine), sync undoes the rebase, keeps your commit, names the files, and stops before linking. It never resolves a conflict by guessing. If the push fails (say, a server with no push access), the commit is kept, sync says so and carries on; the next sync from a machine with access pushes it. Offline, it links from the local repo. It never creates a branch on the remote.

`auto_pull_before_apply: false` in `config.yml` makes sync behave as `--offline`.

### adopt

Import existing configuration files into management:

```bash
dotgenie adopt ~/.config/nvim                              # -> common/home/
dotgenie adopt --scope workstation ~/.config/hypr          # -> workstation/home/
dotgenie adopt --scope host ~/.config/monitors.xml         # -> hosts/<hostname>/home/
dotgenie adopt --scope host /etc/modprobe.d/iwlwifi.conf   # -> hosts/<hostname>/etc/
dotgenie adopt --copy-only ~/.bashrc                       # Copy without symlinking
dotgenie adopt -y ~/.config/*                              # Skip confirmation
```

A directory is linked file by file: `~/.config/nvim` stays a real directory and each file in it is a symlink into the repo. (Older versions linked the whole directory as one symlink, which let `apply` rename files inside the repo. `sync` now converts any such link it finds.)

To move a managed file to another scope, adopt it again with the new `--scope`:

```bash
dotgenie adopt --scope host ~/.config/fish/config.fish     # Promote: copy common's version to this host
dotgenie forget --scope common ~/.config/fish/config.fish  # Optional: drop the common copy
```

The original copy stays in its layer, so other machines keep using it. The symlink moves to the new copy if the new layer wins on this machine (host beats system type, which beats common). To demote, adopt into the lower layer, then `forget` the higher one.

### forget

Remove configuration files from management:

```bash
dotgenie forget --scope host ~/.config/monitors.xml    # Remove host override
dotgenie forget --scope common ~/.bashrc               # Remove from common
dotgenie forget --scope host /etc/modprobe.d/iwlwifi.conf  # Remove system file
dotgenie forget --keep-repo ~/.config/nvim             # Unlink but keep in repo
```

When you forget a file from one layer, the version in the most specific remaining layer (host, then system type, then common) will take effect on the next `apply`.

### status

```bash
dotgenie status                   # Check home files
dotgenie status --system          # Also check system files (etc/, var/)
```

### push-guest

Copy a cut-down environment to a guest host: a machine you log in to but don't own. See [Guest Hosts](#guest-hosts).

```bash
dotgenie push-guest work-box --dry-run   # What would be copied, moved aside, deleted
dotgenie push-guest work-box             # Copy, then install mise and the guest's tools
dotgenie push-guest work-box --no-tools  # Copy files only
```

### upgrade

Upgrade dotgenie to the latest GitHub release:

```bash
dotgenie upgrade                  # Download and install latest version
dotgenie upgrade --check          # Check for updates without installing
```

The upgrade replaces the running binary in-place. If the install directory is not writable, it will prompt you to run with `sudo`.

## Repository Structure

```
~/.dotfiles/
+-- dotfiles/
|   +-- common/
|   |   +-- home/             # -> $HOME (all systems)
|   |   |   +-- .config/
|   |   |       +-- nvim/
|   |   +-- etc/              # -> /etc (all systems, requires sudo)
|   |       +-- environment.d/
|   +-- workstation/
|   |   +-- home/             # -> $HOME (desktops/laptops)
|   |   |   +-- .config/
|   |   |       +-- hypr/
|   |   +-- etc/              # -> /etc (desktops/laptops)
|   |       +-- udev/rules.d/
|   +-- server/
|   |   +-- home/             # -> $HOME (headless servers)
|   +-- guest/                # Not linked: sent by push-guest
|   |   +-- allow             # What guests take from common/home
|   |   +-- home/             # Guest-only files, e.g. its mise fragment
|   +-- hosts/
|       +-- xenon/
|           +-- home/         # -> $HOME (this host only)
|           |   +-- .config/
|           |       +-- mise/conf.d/30-host.toml   # This host's packages + tools
|           +-- etc/          # -> /etc (this host only)
|               +-- modprobe.d/
|                   +-- iwlwifi.conf
+-- config.yml                      # Shared config (committed)
+-- config.local.yml          # Machine-specific config (gitignored)
+-- README.md
```

### Layering

Files are applied in order, with later layers overriding earlier ones:

1. `common/` - Applied to all systems
2. `workstation/` or `server/` - Applied only on systems of that type (`system_type` in `config.local.yml`)
3. `hosts/<hostname>/` - Applied only on the matching host

This lets you have a base config in `common/` and override specific files per-host.

The system types are `workstation` and `server`. `status` and `sync` print the layers that apply on this machine and what each holds, for example:

```
Layers:      common (42 files, mise 10-common.toml) -> server (1 file, mise 20-system.toml) -> hosts/boron (3 files)
```

They warn if `system_type` is unset, isn't a known type, or names a layer with no files. `--scope` for `adopt` and `forget` takes `common`, a system type, or `host`; anything else is an error.

### Targets

Each layer can contain multiple targets:

| Target | Destination | Requires sudo |
|--------|-------------|---------------|
| `home/` | `$HOME` | No |
| `etc/` | `/etc` | Yes |
| `var/` | `/var` | Yes |
| `usr/` | `/usr` | Yes |

`sync` always checks system targets and asks before running sudo; `status --system` includes them in the report.

## Package Management

Packages and dev tools are mise config, kept in each layer as a fragment under `home/.config/mise/conf.d/`. They're ordinary files in the layer, so sync links them into `~/.config/mise/conf.d/` like any other, and mise loads that directory in name order. Name them by layer so the order matches the layering:

| Layer | Fragment |
|-------|----------|
| `common/` | `home/.config/mise/conf.d/10-common.toml` |
| `workstation/`, `server/` | `home/.config/mise/conf.d/20-system.toml` |
| `hosts/<hostname>/` | `home/.config/mise/conf.d/30-host.toml` |

A later fragment overrides an earlier one where they set the same thing; otherwise they add up. Because the merged config is mise's own global config, every mise command and your shell see the same tools that sync installs, with no flags. Sync runs `mise bootstrap --only packages,tools` (with `--dry-run` under `sync --dry-run`) from your home directory, which installs the host's matching system packages and the declared tools.

`~/.config/mise/config.toml` is read after `conf.d`, so anything in it overrides the layers, and `mise use -g` writes there. Sync notes it if that file has a `[tools]` table; move those tools into a fragment to keep them in the repo.

```toml
# dotfiles/common/home/.config/mise/conf.d/10-common.toml - every machine
[bootstrap.packages]
"pacman:git" = "latest"
"apt:git"    = "latest"
"dnf:git"    = "latest"

"pacman:fish" = "latest"
"apt:fish"    = "latest"
"dnf:fish"    = "latest"

# brew: MUST be gated with os = ["macos"] or mise installs Homebrew
# itself on Linux.
[bootstrap.packages."brew:git"]
version = "latest"
os = ["macos"]

[tools]
neovim = "latest"
ripgrep = "latest"
node = "lts"
```

```toml
# dotfiles/workstation/home/.config/mise/conf.d/20-system.toml - system_type: workstation
[bootstrap.packages]
"pacman:base-devel"      = "latest"
"apt:build-essential"    = "latest"
"dnf:@development-tools" = "latest"
"pacman:ghostty"         = "latest"   # pacman picks up chaotic-aur on Arch

[tools]
go = "latest"
lazygit = "latest"
```

Rules of thumb:

- `pacman:`, `apt:`, `dnf:` entries are safe as flat strings. mise auto-skips a manager that isn't installed on the host, so one fragment can declare the same package three ways.
- `brew:` entries must use the table form with `os = ["macos"]`. Without that gate, mise will bootstrap Homebrew on a Linux host.
- `[tools]` entries are universal - mise handles cross-OS builds.
- Any package in `[bootstrap.packages]` can be marked `state = "absent"` to declare it removed. (Tools don't support that yet; uninstall them manually.)

See [mise bootstrap docs](https://mise.jdx.dev/bootstrap.html) for the full format, including services, files, firewall rules, macOS defaults, and per-OS filters.

## Guest Hosts

Some machines aren't yours: servers you log in to, where your personal repo, its credentials and its push access don't belong. `dotgenie push-guest <host>` sends them a subset of your environment as plain files, from your own machine, over ssh:

- `dotfiles/guest/allow` lists what the guest takes from `common/home`, one path per line. A directory takes everything under it; `!path` excludes. Nothing else in common goes, including files added to common later.
- `dotfiles/guest/home/` is the guest layer. Everything in it goes too, and it wins over common at the same path. Its mise fragment, `.config/mise/conf.d/20-system.toml`, should hold `[tools]` only: nothing that needs sudo.
- Only committed files go. Uncommitted edits and anything git ignores (machine state such as fish's `fish_variables`) stay behind.

```
# dotfiles/guest/allow
.config/fish
!.config/fish/conf.d/grc.fish
.config/nvim
.config/starship.toml
```

The guest gets no clone, no dotgenie and no git credentials, and edits made there don't flow back. The host name is whatever ssh accepts (a `~/.ssh/config` alias or `user@host`) and is never written to the repo.

On the guest, `~/.local/state/dotgenie/guest-manifest` lists what the last push put there. A push moves aside any file it would overwrite that isn't on that list (`<file>.dotgenie-bak.<time>`), deletes listed files it no longer sends, and touches nothing else. Files go as one tar archive over a single ssh connection; it holds only files and symlinks, so existing directories keep their modes. Then it installs mise into `~/.local/bin` if it's missing and runs `mise install` for the guest's tools. The guest needs `tar` and outbound access to the tools' downloads (GitHub releases, for most).

Your login shell on the guest isn't changed.

## Configuration

`config.yml` (committed) holds shared preferences:

```yaml
repo_version: 7
auto_pull_before_apply: true
auto_commit_after_adopt: true
auto_push_after_adopt: false
git_author: Your Name <you@example.com>
```

`git_author` is who dotgenie commits as (`sync`, `adopt`, `forget`), on every machine. It's passed to each commit with `git -c`, so git's own config isn't changed. A server with no git identity can still commit. `new` and `init` fill it from the machine's git identity, or ask once. `sync` fills an empty one from the identity of any machine that has one, and commits it. Without `git_author`, dotgenie uses the machine's git identity; with neither, it says how to fix it.

`config.local.yml` (gitignored) holds machine-specific settings:

```yaml
os: arch
system_type: workstation
hostname: xenon
packages_hash: 3f1c0a9e2b7d4c51   # what sync last installed here
```

## Upgrading

### From 3.0 (`mise/mise.<layer>.toml`)

3.0 kept the mise config in `mise/` and selected overlays with `mise -E`. It now lives in the layers. Move the files (`git mv` keeps their history) and commit:

```bash
cd ~/.dotfiles
mkdir -p dotfiles/common/home/.config/mise/conf.d dotfiles/workstation/home/.config/mise/conf.d
git mv mise/mise.toml dotfiles/common/home/.config/mise/conf.d/10-common.toml
git mv mise/mise.workstation.toml dotfiles/workstation/home/.config/mise/conf.d/20-system.toml
# likewise mise.server.toml -> server/.../20-system.toml,
# mise.<hostname>.toml -> hosts/<hostname>/.../30-host.toml
```

Until then, sync finds no fragments, skips the package install and says how to move them.

### From 2.x (`packages/*.yml`)

2.x had its own installer reading `packages/*.yml`; those files are no longer read, and sync says so. Convert each one into its layer's fragment:

1. For each entry under `packages:`, add `"pacman:<name>"`, `"apt:<name>"` and `"dnf:<name>"` under `[bootstrap.packages]`, with the right name per distro. mise uses whichever manager the host has. For macOS, add the table form with `os = ["macos"]`.
2. Move `mise_packages:` entries into `[tools]`.
3. `common.yml` becomes `10-common.toml`; `workstation.yml` and `server.yml` become that layer's `20-system.toml`.
4. Delete `packages/` and commit.
5. Run `dotgenie sync --packages --dry-run`; when it shows what you expect, run it without `--dry-run`.

For the shape, run `dotgenie new --dotfiles /tmp/scratch` and look at its fragments.

## Building from Source

```bash
git clone https://github.com/simonm/dotgenie-cli
cd dotgenie-cli
go build -o dotgenie ./cmd/dotgenie
```

## License

MIT

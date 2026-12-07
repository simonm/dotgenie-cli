package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// installMise installs the mise version manager if it is not already present.
// bootstrap.go calls this before running `mise bootstrap`.
func installMise(dryRun bool) error {
	if checkCommand("mise") {
		return nil
	}

	// Also check the default install location
	home, _ := os.UserHomeDir()
	miseBin := filepath.Join(home, ".local", "bin", "mise")
	if _, err := os.Stat(miseBin); err == nil {
		return nil
	}

	if dryRun {
		fmt.Println("  [dry-run] would install mise via https://mise.run")
		return nil
	}

	fmt.Println("  Installing mise...")

	installCmd := exec.Command("sh", "-c", "curl -fsSL https://mise.run | sh")
	installCmd.Stdin = os.Stdin
	installCmd.Stdout = os.Stdout
	installCmd.Stderr = os.Stderr
	if err := installCmd.Run(); err != nil {
		return fmt.Errorf("installing mise: %w", err)
	}

	// Verify
	if _, err := os.Stat(miseBin); err != nil {
		return fmt.Errorf("mise was installed but not found at %s", miseBin)
	}

	fmt.Println("  Successfully installed mise")
	return nil
}

// findMiseBin returns the path to the mise binary, checking PATH first and
// then the default install location. Returns empty string if not found.
func findMiseBin() string {
	if path, err := exec.LookPath("mise"); err == nil {
		return path
	}

	home, _ := os.UserHomeDir()
	miseBin := filepath.Join(home, ".local", "bin", "mise")
	if _, err := os.Stat(miseBin); err == nil {
		return miseBin
	}

	return ""
}

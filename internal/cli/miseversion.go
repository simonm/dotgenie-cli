package cli

import (
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// minMiseVersion is the oldest mise that reads the layers' fragments: 2026.8.4
// added table entries such as "brew:kitty" = { os = ["macos"] } to
// [bootstrap.packages] (jdx/mise#11809). An older mise rejects the whole file,
// and since mise reads ~/.config/mise/conf.d on every command, every mise call
// (the shell prompt hook included) fails until it's upgraded.
var minMiseVersion = miseVersion{2026, 8, 4}

type miseVersion struct{ Year, Minor, Patch int }

func (v miseVersion) String() string { return fmt.Sprintf("%d.%d.%d", v.Year, v.Minor, v.Patch) }

func (v miseVersion) less(o miseVersion) bool {
	if v.Year != o.Year {
		return v.Year < o.Year
	}
	if v.Minor != o.Minor {
		return v.Minor < o.Minor
	}
	return v.Patch < o.Patch
}

var miseVersionRe = regexp.MustCompile(`\b(\d{4})\.(\d{1,2})\.(\d+)\b`)

// parseMiseVersion finds the version in `mise --version` output, such as
// "2026.12.4 macos-arm64 (2026-12-06)". Older releases may print warnings
// first, so it takes the first YYYY.M.P anywhere in the output.
func parseMiseVersion(out string) (miseVersion, bool) {
	m := miseVersionRe.FindStringSubmatch(out)
	if m == nil {
		return miseVersion{}, false
	}
	var v miseVersion
	v.Year, _ = strconv.Atoi(m[1])
	v.Minor, _ = strconv.Atoi(m[2])
	v.Patch, _ = strconv.Atoi(m[3])
	return v, true
}

// miseUpgradeHint says how to upgrade mise, going by where the binary lives.
func miseUpgradeHint(bin string) string {
	switch {
	case strings.Contains(bin, "/homebrew/") || strings.Contains(bin, "/Cellar/") || strings.Contains(bin, "linuxbrew"):
		return "brew upgrade mise"
	case strings.HasPrefix(bin, "/usr/bin/"):
		return "upgrade the mise package with the system package manager"
	default:
		return "mise self-update"
	}
}

// checkMiseVersion fails when bin is older than minMiseVersion. If the
// version can't be read it warns and carries on: mise bootstrap will report
// anything it can't parse itself.
func checkMiseVersion(bin string) error {
	out, err := exec.Command(bin, "--version").CombinedOutput()
	v, ok := parseMiseVersion(string(out))
	if err != nil || !ok {
		fmt.Printf("  Warning: couldn't read the mise version from %s --version; it needs %s or later\n", bin, minMiseVersion)
		return nil
	}
	return compareMiseVersion(bin, v)
}

func compareMiseVersion(bin string, v miseVersion) error {
	if v.less(minMiseVersion) {
		return fmt.Errorf("mise %s at %s is too old: the layers' fragments need %s or later. Upgrade it (%s), then sync again",
			v, bin, minMiseVersion, miseUpgradeHint(bin))
	}
	return nil
}

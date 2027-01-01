package assist

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/noa-nix/noa/internal/lang"
)

// reports are fixed commands that only read. Process arguments are left out
// because they can contain passwords.
var reports = map[string]struct {
	what string
	cmds [][]string
}{
	"failed-services": {lang.N("Looking for failed services"), [][]string{
		{"systemctl", "--failed", "--no-pager", "--plain"}, {"systemctl", "--user", "--failed", "--no-pager", "--plain"}}},
	"processes": {lang.N("Looking at running programs"), [][]string{{"top", "-b", "-n", "2", "-d", "1", "-w", "120", "-o", "%CPU"}}},
	"disks":     {lang.N("Looking at the disks"), [][]string{{"df", "-h", "-x", "tmpfs", "-x", "devtmpfs", "-x", "efivarfs"}, {"lsblk", "-o", "NAME,SIZE,TYPE,FSTYPE,MOUNTPOINTS,MODEL"}}},
	"memory":    {lang.N("Looking at the memory"), [][]string{{"free", "-h"}}},
	"errors":    {lang.N("Reading recent errors"), [][]string{{"journalctl", "-b", "-p", "err", "-n", "80", "--no-pager", "-o", "short-iso", "--no-hostname"}}},
	"hardware":  {lang.N("Looking at the hardware"), nil},
	"sensors":   {lang.N("Reading temperatures and fans"), nil},
	"restart":   {lang.N("Checking whether a restart is due"), nil},
}

func topics() []string { return slices.Sorted(maps.Keys(reports)) }

func (s *Session) report(ctx context.Context, a map[string]string) (string, error) {
	r, ok := reports[a["topic"]]
	if !ok {
		return "", fmt.Errorf("topic must be one of: %s", strings.Join(topics(), ", "))
	}
	s.Notify(lang.T(r.what))
	switch a["topic"] {
	case "hardware":
		return hardware(), nil
	case "sensors":
		return sensors("/sys/class/hwmon"), nil
	case "restart":
		if parts := RestartFor(); len(parts) > 0 {
			return "A restart is due: the active system has a newer " + strings.Join(parts, " and ") + " than the one that was loaded when the computer started. It is not urgent unless it fixes a problem.", nil
		}
		return "No restart is due.", nil
	}
	var parts []string
	var errs []error
	found := false
	for _, c := range r.cmds {
		out, err := s.Run.Run(ctx, nil, c[0], c[1:]...)
		found = found || err == nil || strings.TrimSpace(out) != ""
		if a["topic"] == "processes" { // the first round of top is an average since boot
			if i := strings.LastIndex(out, "\ntop - "); i >= 0 {
				out = out[i+1:]
			}
			lines := strings.SplitN(out, "\n", 33)
			out = strings.Join(lines[:min(len(lines), 32)], "\n")
		}
		if err != nil { // often only a part is missing, such as one disk
			errs = append(errs, err)
			out += "\n(incomplete: " + err.Error() + ")"
		}
		parts = append(parts, out)
	}
	if !found {
		return "", errors.Join(errs...)
	}
	return strings.Join(parts, "\n"), nil
}

var unitName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@:_.\\-]*$`)

func (s *Session) readLog(ctx context.Context, a map[string]string) (string, error) {
	unit, user := strings.CutPrefix(a["unit"], "user:")
	if !unitName.MatchString(unit) {
		return "", errors.New("that is not the name of a service")
	}
	s.Notify(lang.F("Reading the log of %s", unit))
	flag := "--unit="
	if user {
		flag = "--user-unit="
	}
	return s.Run.Run(ctx, nil, "journalctl", flag+unit, "-b", "-n", "120", "--no-pager", "-o", "short-iso", "--no-hostname")
}

func read(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func hardware() string {
	var b strings.Builder
	for _, f := range []string{"sys_vendor", "product_name", "board_name", "bios_version"} {
		fmt.Fprintf(&b, "%s: %s\n", f, read("/sys/class/dmi/id/"+f))
	}
	for line := range strings.Lines(read("/proc/cpuinfo")) {
		if strings.HasPrefix(line, "model name") {
			b.WriteString(line)
			break
		}
	}
	cards, _ := filepath.Glob("/sys/class/drm/card[0-9]")
	for _, c := range cards {
		driver, _ := os.Readlink(c + "/device/driver")
		fmt.Fprintf(&b, "graphics: vendor %s device %s driver %s\n", read(c+"/device/vendor"), read(c+"/device/device"), filepath.Base(driver))
	}
	fmt.Fprintf(&b, "kernel: %s\n", read("/proc/sys/kernel/osrelease"))
	return b.String()
}

func sensors(root string) string {
	var b strings.Builder
	chips, _ := filepath.Glob(filepath.Join(root, "hwmon*"))
	for _, chip := range chips {
		inputs, _ := filepath.Glob(filepath.Join(chip, "*_input"))
		for _, in := range inputs {
			base := strings.TrimSuffix(in, "_input")
			kind := filepath.Base(base)
			v, err := strconv.ParseFloat(read(in), 64)
			if err != nil {
				continue
			}
			label := read(base + "_label")
			if label == "" {
				label = kind
			}
			switch {
			case strings.HasPrefix(kind, "temp"):
				fmt.Fprintf(&b, "%s %s: %.0f °C\n", read(filepath.Join(chip, "name")), label, v/1000)
			case strings.HasPrefix(kind, "fan"):
				fmt.Fprintf(&b, "%s %s: %.0f rpm\n", read(filepath.Join(chip, "name")), label, v)
			}
		}
	}
	return b.String()
}

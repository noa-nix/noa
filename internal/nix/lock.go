package nix

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// InputChange is a flake input that points somewhere else after an update.
type InputChange struct {
	Name     string
	From, To time.Time
}

// String describes the change the way people think about it: "+4 days".
func (c InputChange) String() string {
	d := c.To.Sub(c.From)
	switch days := int(d.Round(24*time.Hour).Hours() / 24); {
	case days == 1:
		return c.Name + " +1 day"
	case days > 1:
		return fmt.Sprintf("%s +%d days", c.Name, days)
	case d > 0:
		return fmt.Sprintf("%s +%d h", c.Name, max(1, int(d.Hours())))
	}
	return c.Name + " changed"
}

type lockFile struct {
	Root  string `json:"root"`
	Nodes map[string]struct {
		Inputs map[string]json.RawMessage `json:"inputs"`
		Locked struct {
			LastModified int64  `json:"lastModified"`
			NarHash      string `json:"narHash"`
			Rev          string `json:"rev"`
		} `json:"locked"`
	} `json:"nodes"`
}

// CompareLocks returns the direct inputs that differ, by name, and how many
// inputs the flake has.
func CompareLocks(before, after []byte) (changes []InputChange, total int, err error) {
	var a, b lockFile
	if err := json.Unmarshal(before, &a); err != nil {
		return nil, 0, fmt.Errorf("flake.lock: %w", err)
	}
	if err := json.Unmarshal(after, &b); err != nil {
		return nil, 0, fmt.Errorf("updated flake.lock: %w", err)
	}
	for name, ref := range b.Nodes[b.Root].Inputs {
		var node string
		if json.Unmarshal(ref, &node) != nil {
			continue // "follows" another input
		}
		total++
		var oldNode string
		_ = json.Unmarshal(a.Nodes[a.Root].Inputs[name], &oldNode)
		x, y := a.Nodes[oldNode].Locked, b.Nodes[node].Locked
		if x.NarHash != y.NarHash || x.Rev != y.Rev {
			changes = append(changes, InputChange{name, time.Unix(x.LastModified, 0), time.Unix(y.LastModified, 0)})
		}
	}
	slices.SortFunc(changes, func(a, b InputChange) int { return strings.Compare(a.Name, b.Name) })
	return changes, total, nil
}

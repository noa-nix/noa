package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOnBattery(t *testing.T) {
	type supply map[string]string
	battery := func(status string) supply { return supply{"type": "Battery", "status": status} }
	mains := func(online string) supply { return supply{"type": "Mains", "online": online} }
	for name, c := range map[string]struct {
		supplies []supply
		want     bool
	}{
		"nothing known":     {nil, false},
		"plugged in":        {[]supply{mains("1"), battery("Charging")}, false},
		"holds its charge":  {[]supply{mains("1"), battery("Discharging")}, false},
		"on battery":        {[]supply{mains("0"), battery("Discharging")}, true},
		"one port is used":  {[]supply{mains("0"), {"type": "USB", "online": "1"}, battery("Full")}, false},
		"only a battery":    {[]supply{battery("Discharging")}, true},
		"full, no adapter":  {[]supply{battery("Full")}, false},
		"empty ports of PC": {[]supply{{"type": "USB", "online": "0"}}, false},
		"PC with a mouse":   {[]supply{{"type": "Battery", "status": "Discharging", "scope": "Device"}}, false},
	} {
		dir := t.TempDir()
		for i, s := range c.supplies {
			for file, text := range s {
				p := filepath.Join(dir, string(rune('a'+i)), file)
				if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(text+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		if got := onBattery(dir); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

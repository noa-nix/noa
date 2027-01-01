// Package config reads /etc/noa and ~/.config/noa.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/noa-nix/noa/internal/agent"
	"github.com/noa-nix/noa/internal/lang"
)

// Provider is an AI service. The order in the file is the fallback order.
type Provider struct {
	Kind   string            `yaml:"kind"` // claude, codex or chat
	Name   string            `yaml:"name"`
	URL    string            `yaml:"url"`
	Key    string            `yaml:"key-file"`
	Paid   *bool             `yaml:"paid"`
	Models map[string]string `yaml:"models"` // by level: fast, normal, thorough
}

// Config holds the settings.
type Config struct {
	Repo      string     `yaml:"repo"`
	Host      string     `yaml:"host"`
	Inputs    []string   `yaml:"inputs"` // what update touches; all if empty
	Providers []Provider `yaml:"providers"`

	// Lets update look at GitHub with the login of the gh program. noa never
	// uses the login of another program unless its owner turned that on.
	UseGHLogin bool `yaml:"use-gh-login"`

	// Pushes the commits once the new system is active.
	Push bool `yaml:"push"`

	// What noa speaks: en or de. Empty means the one of the locale.
	Language string `yaml:"language"`

	Instructions string   `yaml:"-"`
	CommandDirs  []string `yaml:"-"`
}

// systemDir holds the settings for all users.
var systemDir = "/etc/noa"

// Dirs are the places noa reads settings from, the user's last.
// NOA_CONFIG_DIR replaces the user's directory.
func Dirs() []string {
	dirs := []string{systemDir}
	if d := os.Getenv("NOA_CONFIG_DIR"); d != "" {
		return append(dirs, d)
	}
	if d, err := os.UserConfigDir(); err == nil {
		dirs = append(dirs, filepath.Join(d, "noa"))
	}
	return dirs
}

// Load reads all directories. A setting in a later one replaces the earlier
// one, while instructions add up.
func Load(dirs []string) (*Config, error) {
	c := &Config{Repo: "/etc/nixos", Providers: []Provider{{Kind: "claude"}}}
	for _, d := range dirs {
		c.CommandDirs = append(c.CommandDirs, filepath.Join(d, "commands"))
		file := filepath.Join(d, "config.yaml")
		data, err := os.ReadFile(file)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(c); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		for name, on := range map[string]bool{"use-gh-login": c.UseGHLogin, "push": c.Push} {
			if on && d == systemDir {
				return nil, errors.New(lang.F("%s: %s is up to each user, so it only works in ~/.config/noa/config.yaml", file, name))
			}
		}
		text, err := os.ReadFile(filepath.Join(d, "instructions.md"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if s := strings.TrimSpace(string(text)); s != "" {
			c.Instructions = strings.TrimSpace(c.Instructions + "\n\n" + s)
		}
	}
	if c.Host == "" {
		h, err := os.Hostname()
		if err != nil {
			return nil, err
		}
		c.Host = h
	}
	return c, nil
}

var (
	claudeModels = map[string]string{"fast": "haiku", "normal": "sonnet", "thorough": "opus"}
	codexEfforts = map[string]string{"fast": "low", "normal": "medium", "thorough": "high"}
)

// Agents builds the providers for a level.
func (c *Config) Agents(level string) ([]agent.Provider, error) {
	var out []agent.Provider
	for _, p := range c.Providers {
		model := p.Models[level]
		if model == "" {
			model = p.Models["normal"]
		}
		switch p.Kind {
		case "claude":
			if model == "" {
				model = claudeModels[level]
			}
			out = append(out, agent.Claude{Model: model})
		case "codex": // without a model it picks its own
			out = append(out, agent.Codex{Model: model, Effort: codexEfforts[level]})
		case "chat":
			if p.Name == "" || p.URL == "" || model == "" {
				return nil, errors.New(lang.T("a chat provider needs name, url and models.normal"))
			}
			var key string
			if p.Key != "" {
				data, err := os.ReadFile(p.Key)
				if err != nil {
					return nil, fmt.Errorf(lang.T("key of %s: %w"), p.Name, err)
				}
				key = strings.TrimSpace(string(data))
			}
			// With a key, assume it costs money unless told otherwise
			paid := key != ""
			if p.Paid != nil {
				paid = *p.Paid
			}
			out = append(out, agent.Chat{Label: p.Name, URL: p.URL, Model: model, Key: key, Costs: paid})
		default:
			return nil, errors.New(lang.F("unknown provider kind %q (known: claude, codex, chat)", p.Kind))
		}
	}
	return out, nil
}

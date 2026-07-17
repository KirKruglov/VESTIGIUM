package config

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"strconv"

	"github.com/KirKruglov/vestigium/internal/output"
	"gopkg.in/yaml.v3"
)

// Config is the resolved configuration after defaults and any file overrides.
type Config struct {
	Models  Models
	Budget  int
	Journal Journal
}

// Models names the vendor bound to each debate role.
type Models struct {
	A string // role A — hypotheses
	B string // role B — refutation
}

// Journal holds journal-related settings.
type Journal struct {
	Track bool // git-track the .vestigium/journal directory
}

// Default returns the built-in configuration used when no file is present.
func Default() Config {
	return Config{
		Models:  Models{A: "claude", B: "codex"},
		Budget:  5,
		Journal: Journal{Track: true},
	}
}

// supportedVendors is the set of vendor values accepted for model roles.
var supportedVendors = map[string]bool{
	"claude": true,
	"codex":  true,
}

// fileConfig mirrors the YAML schema with pointer fields so absent keys stay
// nil and only explicitly set keys overlay the defaults.
type fileConfig struct {
	Models *struct {
		A *string `yaml:"a"`
		B *string `yaml:"b"`
	} `yaml:"models"`
	Budget  *int `yaml:"budget"`
	Journal *struct {
		Track *bool `yaml:"track"`
	} `yaml:"journal"`
}

// Load reads the configuration for repoRoot and resolves it against defaults.
//
// Absent file → Default(), nil. Existing but unreadable file (permission / IO)
// → environment error (code 3). Existing and readable but invalid YAML, unknown
// key, or unsupported vendor → usage error (code 2).
func Load(repoRoot string) (Config, error) {
	path := ConfigPath(repoRoot)

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Default(), nil
		}
		return Config{}, &output.CodedError{
			Code:    output.ExitEnvironment,
			Message: "cannot read the config file",
			Cause:   err.Error(),
			Hint:    "check the access permissions for " + path,
		}
	}

	var fc fileConfig
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&fc); err != nil {
		// An empty or whitespace-only file decodes to io.EOF; that is not an invalid
		// config, it just sets no overrides, so it resolves to the defaults like an
		// absent file. Any other decode error is a genuine usage error.
		if errors.Is(err, io.EOF) {
			return Default(), nil
		}
		return Config{}, &output.CodedError{
			Code:    output.ExitUsage,
			Message: "invalid config file",
			Cause:   err.Error(),
			Hint:    "fix " + path,
		}
	}

	cfg := Default()
	if fc.Models != nil {
		if fc.Models.A != nil {
			cfg.Models.A = *fc.Models.A
		}
		if fc.Models.B != nil {
			cfg.Models.B = *fc.Models.B
		}
	}
	if fc.Budget != nil {
		cfg.Budget = *fc.Budget
	}
	if fc.Journal != nil && fc.Journal.Track != nil {
		cfg.Journal.Track = *fc.Journal.Track
	}

	if err := validate(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// validate rejects model roles that do not map to a supported vendor and a
// negative budget. A zero budget is allowed.
func validate(cfg Config) error {
	if !supportedVendors[cfg.Models.A] {
		return usageVendorError("models.a", cfg.Models.A)
	}
	if !supportedVendors[cfg.Models.B] {
		return usageVendorError("models.b", cfg.Models.B)
	}
	if cfg.Budget < 0 {
		return &output.CodedError{
			Code:    output.ExitUsage,
			Message: "budget must be zero or positive",
			Cause:   strconv.Itoa(cfg.Budget),
			Hint:    "set budget to 0 or a positive integer",
		}
	}
	return nil
}

func usageVendorError(key, value string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitUsage,
		Message: "unsupported vendor in " + key + ": " + value,
		Hint:    "allowed values: claude, codex",
	}
}

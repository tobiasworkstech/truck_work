// Package config loads the shared root config.yml.
//
// Resolution order:
//  1. The explicit path argument, if non-empty.
//  2. $CONFIG_FILE environment variable.
//  3. config.yml in the current working directory or any of its first
//     three parents (so `cd services/<svc> && go run ...` finds the
//     repo-root file without a make target needing to set CONFIG_FILE).
//
// If no file is found, defaults are returned with Found=false. Callers
// can decide whether that's acceptable (it is for dev; production should
// fail loudly).
package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type File struct {
	Auth          Auth          `yaml:"auth"`
	TLS           TLS           `yaml:"tls"`
	Observability Observability `yaml:"observability"`

	// Resolved path of the file that was loaded. Empty if defaults.
	Path string `yaml:"-"`
	// True iff a file was actually parsed (vs. defaults).
	Found bool `yaml:"-"`
}

type Auth struct {
	Enabled  bool     `yaml:"enabled"`
	DevLogin DevLogin `yaml:"dev_login"`
	OIDC     OIDC     `yaml:"oidc"`
}

type OIDC struct {
	Issuer   string `yaml:"issuer"`
	ClientID string `yaml:"client_id"`
}

type DevLogin struct {
	Enabled bool `yaml:"enabled"`
}

type TLS struct {
	Enabled  bool   `yaml:"enabled"`
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
}

type Observability struct {
	Logs    bool `yaml:"logs"`
	Metrics bool `yaml:"metrics"`
	Trace   bool `yaml:"trace"`
	Grafana bool `yaml:"grafana"`
}

func defaults() File {
	return File{
		Auth: Auth{
			Enabled: false,
			DevLogin: DevLogin{
				Enabled: false,
			},
			OIDC: OIDC{
				Issuer:   "http://localhost:8080/realms/truckwork",
				ClientID: "",
			},
		},
		TLS:           TLS{Enabled: false},
		Observability: Observability{},
	}
}

// Load resolves and parses config.yml. If the file is missing, defaults
// are returned with Found=false and Path="".
func Load(explicit string) (File, error) {
	path, err := resolve(explicit)
	if err != nil {
		return File{}, err
	}
	if path == "" {
		f := defaults()
		return f, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return File{}, fmt.Errorf("read %s: %w", path, err)
	}
	f := defaults()
	if err := yaml.Unmarshal(data, &f); err != nil {
		return File{}, fmt.Errorf("parse %s: %w", path, err)
	}
	f.Path = path
	f.Found = true
	return f, nil
}

func resolve(explicit string) (string, error) {
	candidates := []string{}
	if explicit != "" {
		candidates = append(candidates, explicit)
	}
	if env := os.Getenv("CONFIG_FILE"); env != "" {
		candidates = append(candidates, env)
	}

	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("getwd: %w", err)
	}
	dir := cwd
	for i := 0; i < 4; i++ {
		candidates = append(candidates, filepath.Join(dir, "config.yml"))
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}

	for _, c := range candidates {
		if c == "" {
			continue
		}
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			abs, _ := filepath.Abs(c)
			return abs, nil
		}
	}
	return "", nil
}

/*
Copyright 2026 The Leash Authors.
*/

package gateway

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"

	"sigs.k8s.io/yaml"
)

var upstreamNameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// Config is the gateway's registry of model providers and MCP servers. Agents
// reach them at /<provider>/... and /mcp/<server>/...
type Config struct {
	Providers  map[string]*Upstream `json:"providers"`
	MCPServers map[string]*Upstream `json:"mcpServers"`
}

// Upstream is one model provider or MCP server.
type Upstream struct {
	// URL requests are forwarded to, for example https://api.anthropic.com.
	URL string `json:"url"`
	// Auth, if set, makes the gateway add the credential itself, replacing any
	// the agent sent. Agents then never hold the key.
	Auth *UpstreamAuth `json:"auth,omitempty"`

	target    *url.URL
	authValue string
}

// UpstreamAuth injects a credential header.
type UpstreamAuth struct {
	// Header to set, for example x-api-key or Authorization.
	Header string `json:"header"`
	// Prefix before the value, for example "Bearer ".
	Prefix string `json:"prefix,omitempty"`
	// ValueFromEnv names the environment variable holding the credential.
	ValueFromEnv string `json:"valueFromEnv"`
}

// LoadConfig reads a YAML config file.
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseConfig(data, os.Getenv)
}

// ParseConfig parses and validates a YAML config, reading credentials with getenv.
func ParseConfig(data []byte, getenv func(string) string) (*Config, error) {
	cfg := &Config{}
	if err := yaml.UnmarshalStrict(data, cfg); err != nil {
		return nil, fmt.Errorf("parsing gateway config: %w", err)
	}
	if cfg.Providers == nil {
		cfg.Providers = map[string]*Upstream{}
	}
	if cfg.MCPServers == nil {
		cfg.MCPServers = map[string]*Upstream{}
	}
	var errs []error
	for _, kind := range []struct {
		name string
		m    map[string]*Upstream
	}{{"providers", cfg.Providers}, {"mcpServers", cfg.MCPServers}} {
		names := make([]string, 0, len(kind.m))
		for n := range kind.m {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, name := range names {
			if err := kind.m[name].resolve(getenv); err != nil {
				errs = append(errs, fmt.Errorf("%s.%s: %w", kind.name, name, err))
			}
			if !upstreamNameRE.MatchString(name) {
				errs = append(errs, fmt.Errorf("%s.%s: names must be lowercase letters, digits and dashes", kind.name, name))
			}
		}
	}
	if _, clash := cfg.Providers["mcp"]; clash {
		errs = append(errs, errors.New(`providers.mcp: "mcp" is reserved for MCP servers`))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (u *Upstream) resolve(getenv func(string) string) error {
	if u == nil {
		return errors.New("empty entry")
	}
	t, err := url.Parse(u.URL)
	if err != nil {
		return fmt.Errorf("url: %w", err)
	}
	if (t.Scheme != "http" && t.Scheme != "https") || t.Host == "" {
		return fmt.Errorf("url %q must be an absolute http(s) URL", u.URL)
	}
	u.target = t
	if u.Auth != nil {
		if u.Auth.Header == "" || u.Auth.ValueFromEnv == "" {
			return errors.New("auth needs header and valueFromEnv")
		}
		if u.authValue = getenv(u.Auth.ValueFromEnv); u.authValue == "" {
			return fmt.Errorf("auth: environment variable %s is empty", u.Auth.ValueFromEnv)
		}
	}
	return nil
}

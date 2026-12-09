// Package config parses and validates strict YAML configuration for hoshi-api.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/hoshimoe/hoshi-api/internal/ratelimit"
)

// Config is the root YAML configuration schema.
type Config struct {
	Server    ServerConfig         `yaml:"server"`
	Logging   LoggingConfig        `yaml:"logging"`
	Cluster   ClusterConfig        `yaml:"cluster"`
	RateLimit ratelimit.Config     `yaml:"rate_limit"`
	Modules   map[string]yaml.Node `yaml:"modules"`
}

// ServerConfig controls HTTP listener and network behavior.
type ServerConfig struct {
	Listen          string   `yaml:"listen"`
	APIPrefix       string   `yaml:"api_prefix"`
	PublicURL       string   `yaml:"public_url"`
	TrustedProxies  []string `yaml:"trusted_proxies"`
	CORSOrigins     []string `yaml:"cors_origins"`
	ReadTimeoutSec  int      `yaml:"read_timeout_sec"`
	WriteTimeoutSec int      `yaml:"write_timeout_sec"`
	IdleTimeoutSec  int      `yaml:"idle_timeout_sec"`
}

// LoggingConfig configures structured slog output.
type LoggingConfig struct {
	Level  string `yaml:"level"`  // debug | info | warn | error
	Format string `yaml:"format"` // text | json
}

// ClusterConfig configures standalone, hub, or edge statistics synchronization.
type ClusterConfig struct {
	Mode                string     `yaml:"mode"` // standalone | hub | edge
	NodeID              string     `yaml:"node_id"`
	FlushIntervalSec    int        `yaml:"flush_interval_sec"`
	SnapshotTTLSec      int        `yaml:"snapshot_ttl_sec"`
	SQLitePath          string     `yaml:"sqlite_path"`
	RecentMaxRecords    int        `yaml:"recent_max_records"`
	RecentRetentionDays int        `yaml:"recent_retention_days"`
	Hub                 HubConfig  `yaml:"hub"`
	Edge                EdgeConfig `yaml:"edge"`
}

// HubConfig defines the mTLS listener on a hub node.
type HubConfig struct {
	Listen   string `yaml:"listen"`
	CAFile   string `yaml:"ca_file"`
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
}

// EdgeConfig defines how an edge node pushes stats to the hub via mTLS.
type EdgeConfig struct {
	HubURL     string `yaml:"hub_url"`
	ServerName string `yaml:"server_name"`
	CAFile     string `yaml:"ca_file"`
	CertFile   string `yaml:"cert_file"`
	KeyFile    string `yaml:"key_file"`
	SpoolFile  string `yaml:"spool_file"`
}

// Load reads, strictly decodes (rejecting unknown keys), applies defaults, and validates path.
func Load(path string) (*Config, string, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, "", fmt.Errorf("resolve config path %q: %w", path, err)
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil, "", fmt.Errorf("read config %s: %w", absPath, err)
	}
	cfg, err := ParseBytes(raw)
	if err != nil {
		return nil, "", fmt.Errorf("parse %s: %w", absPath, err)
	}
	return cfg, filepath.Dir(absPath), nil
}

// ParseBytes strictly decodes YAML bytes into a validated Config.
func ParseBytes(raw []byte) (*Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, err
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// ApplyDefaults fills sensible zero values.
func (c *Config) ApplyDefaults() {
	if strings.TrimSpace(c.Server.Listen) == "" {
		c.Server.Listen = ":8080"
	}
	if strings.TrimSpace(c.Server.APIPrefix) == "" {
		c.Server.APIPrefix = "/api/v1"
	} else {
		p := "/" + strings.Trim(strings.TrimSpace(c.Server.APIPrefix), "/")
		c.Server.APIPrefix = p
	}
	c.Server.PublicURL = strings.TrimRight(strings.TrimSpace(c.Server.PublicURL), "/")
	if c.Server.ReadTimeoutSec <= 0 {
		c.Server.ReadTimeoutSec = 15
	}
	if c.Server.WriteTimeoutSec <= 0 {
		// Generous default to support streaming large lossless FLAC audio.
		c.Server.WriteTimeoutSec = 180
	}
	if c.Server.IdleTimeoutSec <= 0 {
		c.Server.IdleTimeoutSec = 60
	}

	if strings.TrimSpace(c.Logging.Level) == "" {
		c.Logging.Level = "info"
	}
	if strings.TrimSpace(c.Logging.Format) == "" {
		c.Logging.Format = "text"
	}

	c.Cluster.Mode = strings.ToLower(strings.TrimSpace(c.Cluster.Mode))
	if c.Cluster.Mode == "" {
		c.Cluster.Mode = "standalone"
	}
	if strings.TrimSpace(c.Cluster.NodeID) == "" {
		if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
			c.Cluster.NodeID = strings.TrimSpace(h)
		} else {
			c.Cluster.NodeID = "node-local"
		}
	}
	if c.Cluster.FlushIntervalSec <= 0 {
		c.Cluster.FlushIntervalSec = 3
	}
	if c.Cluster.SnapshotTTLSec <= 0 {
		c.Cluster.SnapshotTTLSec = 5
	}
	if c.Cluster.Mode != "edge" && strings.TrimSpace(c.Cluster.SQLitePath) == "" {
		c.Cluster.SQLitePath = "./hoshi-api.db"
	}
	if c.Cluster.RecentMaxRecords <= 0 {
		c.Cluster.RecentMaxRecords = 5000
	}
	if c.Cluster.RecentRetentionDays <= 0 {
		c.Cluster.RecentRetentionDays = 30
	}
}

// Validate checks cross-field invariants and required mTLS settings.
func (c *Config) Validate() error {
	switch strings.ToLower(c.Logging.Level) {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("logging.level: unsupported value %q", c.Logging.Level)
	}
	switch strings.ToLower(c.Logging.Format) {
	case "text", "json":
	default:
		return fmt.Errorf("logging.format: unsupported value %q", c.Logging.Format)
	}

	switch c.Cluster.Mode {
	case "standalone":
	case "hub":
		if strings.TrimSpace(c.Cluster.Hub.Listen) == "" {
			return errors.New("cluster.hub.listen is required when cluster.mode=hub")
		}
		if c.Cluster.Hub.CAFile == "" || c.Cluster.Hub.CertFile == "" || c.Cluster.Hub.KeyFile == "" {
			return errors.New("cluster.hub.{ca_file,cert_file,key_file} are required when cluster.mode=hub")
		}
	case "edge":
		if strings.TrimSpace(c.Cluster.Edge.HubURL) == "" {
			return errors.New("cluster.edge.hub_url is required when cluster.mode=edge")
		}
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.Cluster.Edge.HubURL)), "https://") {
			return errors.New("cluster.edge.hub_url must use https:// for mTLS")
		}
		if c.Cluster.Edge.CAFile == "" || c.Cluster.Edge.CertFile == "" || c.Cluster.Edge.KeyFile == "" {
			return errors.New("cluster.edge.{ca_file,cert_file,key_file} are required when cluster.mode=edge")
		}
	default:
		return fmt.Errorf("cluster.mode: unsupported value %q (want standalone, hub, or edge)", c.Cluster.Mode)
	}
	return nil
}

// ResolvePath resolves rel relative to baseDir unless rel is already absolute.
func ResolvePath(baseDir, rel string) string {
	s := strings.TrimSpace(rel)
	if s == "" || filepath.IsAbs(s) {
		return s
	}
	return filepath.Join(baseDir, s)
}

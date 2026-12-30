package config

import (
	"strings"
	"time"
)

type Database struct {
	Name     string `yaml:"name"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	Host     string `yaml:"host"`
	Scheme   string `yaml:"-"`
	Timeouts struct {
		Read time.Duration `json:"read"`
		Dial time.Duration `json:"dial"`
	} `yaml:"timeouts"`
}

// Normalize strips the URL scheme from Host (clickhouse-go and remote()
// expect host:port) and remembers it so the driver can enable HTTP/TLS.
func (d *Database) Normalize() {
	host := strings.TrimSpace(d.Host)
	if i := strings.Index(host, "://"); i >= 0 {
		d.Scheme = strings.ToLower(host[:i])
		host = host[i+3:]
	}
	if i := strings.IndexByte(host, '/'); i >= 0 {
		host = host[:i]
	}
	d.Host = host
}

type TableFilter string

type Tables struct {
	Force   bool                   `yaml:"force"`
	Only    []string               `yaml:"only"`
	Skip    []string               `yaml:"skip"`
	Filters map[string]TableFilter `yaml:"filters"`
}

type Config struct {
	Source      Database `yaml:"source"`
	Destination Database `yaml:"destination"`
	Truncate    bool     `yaml:"truncate"`
	Recreate    bool     `yaml:"recreate"`
	Tables      Tables   `yaml:"tables"`
}

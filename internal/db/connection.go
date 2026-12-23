// Package db manages database connections, query execution and schema introspection.
package db

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Driver identifies a supported database engine.
type Driver string

const (
	Postgres   Driver = "postgres"
	ClickHouse Driver = "clickhouse"
	SQLite     Driver = "sqlite"
	// MySQL is MySQL and MariaDB: one protocol, one driver.
	MySQL Driver = "mysql"
)

// Connection is a saved connection profile. The password lives in the OS keychain,
// never in this struct's JSON.
type Connection struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Driver Driver `json:"driver"`
	// Path is the database file (SQLite only, which uses neither the server fields below
	// nor a password).
	Path string `json:"path,omitempty"`
	Host string `json:"host"`
	Port int    `json:"port"`
	// Database is the default database; empty means "postgres" (Postgres), the user's
	// server-side default database (ClickHouse) or none selected (MySQL).
	// Other databases of the same cluster are reachable with WithDatabase.
	Database string `json:"database"`
	User     string `json:"user"`
	// TLS enables encrypted transport with the server's certificate and host
	// name verified (Postgres sslmode=verify-full, ClickHouse over HTTPS).
	TLS bool `json:"tls"`
	// TLSInsecure skips that verification (self-signed or private CAs): the
	// traffic is encrypted but a man in the middle can read it.
	TLSInsecure bool `json:"tlsInsecure"`
	// ReadOnly makes Flint refuse statements that modify data.
	ReadOnly bool `json:"readOnly"`
}

// DefaultPort returns the conventional port for the driver.
func (c Connection) DefaultPort() int {
	switch c.Driver {
	case Postgres:
		return 5432
	case ClickHouse:
		// ClickHouse is reached over its HTTP interface.
		if c.TLS {
			return 8443
		}
		return 8123
	case MySQL:
		return 3306
	}
	return 0
}

// DefaultDatabase is the database Flint opens when none is chosen: the profile's, or for
// Postgres the always-present "postgres" (enough to list the cluster). ClickHouse returns ""
// so the server applies the user's own default_database, which may not be "default"; MySQL
// returns "" too: the session then has no database until a statement names one.
func (c Connection) DefaultDatabase() string {
	switch {
	case c.Database != "":
		return c.Database
	case c.Driver == Postgres:
		return "postgres"
	case c.Driver == SQLite:
		return sqliteMain
	}
	return ""
}

// WithDatabase returns the profile pointed at another database of the same server
// (same host, user and password). An empty name keeps the profile's default.
func (c Connection) WithDatabase(name string) Connection {
	if name != "" {
		c.Database = name
	}
	return c
}

// Normalized trims fields and fills defaults.
func (c Connection) Normalized() Connection {
	c.Name = strings.TrimSpace(c.Name)
	if c.Driver == SQLite {
		return c.normalizedFile()
	}
	c.Path = ""
	c.Host = strings.TrimSpace(c.Host)
	c.Database = strings.TrimSpace(c.Database)
	c.User = strings.TrimSpace(c.User)
	if c.Port == 0 {
		c.Port = c.DefaultPort()
	}
	if c.Name == "" && c.Database == "" {
		c.Name = c.Host
	} else if c.Name == "" {
		c.Name = fmt.Sprintf("%s@%s", c.Database, c.Host)
	}
	return c
}

// normalizedFile is Normalized for a database file: the path made absolute when it starts
// with "~", and the server fields (left from another driver in the form) dropped.
func (c Connection) normalizedFile() Connection {
	file := Connection{ID: c.ID, Name: c.Name, Driver: c.Driver, Path: strings.TrimSpace(c.Path), ReadOnly: c.ReadOnly}
	if rest, ok := strings.CutPrefix(filepath.ToSlash(file.Path), "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			file.Path = filepath.Join(home, rest)
		}
	}
	if file.Name == "" && file.Path != "" {
		file.Name = filepath.Base(file.Path)
	}
	return file
}

// Validate reports the first problem with the profile.
func (c Connection) Validate() error {
	switch c.Driver {
	case Postgres, ClickHouse, MySQL:
	case SQLite:
		if !filepath.IsAbs(c.Path) {
			return errors.New("the full path of the database file is required")
		}
		return nil
	default:
		return fmt.Errorf("unsupported driver %q", c.Driver)
	}
	if c.Host == "" {
		return errors.New("host is required")
	}
	if c.Port <= 0 || c.Port > 65535 {
		return fmt.Errorf("invalid port %d", c.Port)
	}
	if c.User == "" {
		return errors.New("user is required")
	}
	return nil
}

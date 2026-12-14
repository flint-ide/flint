package main

// The demo repository's files at each step.

const serverV1 = `package server

import (
	"fmt"
	"net/http"
)

// Server answers the API.
type Server struct {
	mux  *http.ServeMux
	addr string
}

// New returns a server listening on addr.
func New(addr string) *Server {
	s := &Server{mux: http.NewServeMux(), addr: addr}
	s.mux.HandleFunc("/", s.index)
	return s
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	fmt.Fprintln(w, "hello")
}

// Run serves until the listener fails.
func (s *Server) Run() error {
	return http.ListenAndServe(s.addr, s.mux)
}
`

const serverV2 = `package server

import (
	"fmt"
	"log"
	"net/http"
)

// Server answers the API.
type Server struct {
	mux  *http.ServeMux
	addr string
}

// New returns a server listening on addr.
func New(addr string) *Server {
	s := &Server{mux: http.NewServeMux(), addr: addr}
	s.mux.HandleFunc("/", s.index)
	s.mux.HandleFunc("/healthz", s.health)
	return s
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	log.Printf("%s %s", r.Method, r.URL.Path)
	fmt.Fprintln(w, "hello")
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

// Run serves until the listener fails.
func (s *Server) Run() error {
	return http.ListenAndServe(s.addr, s.mux)
}
`

const serverV3 = `package server

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"
)

// Server answers the API.
type Server struct {
	mux  *http.ServeMux
	addr string
	http *http.Server
}

// New returns a server listening on addr.
func New(addr string) *Server {
	s := &Server{mux: http.NewServeMux(), addr: addr}
	s.mux.HandleFunc("/", s.index)
	s.mux.HandleFunc("/healthz", s.health)
	s.http = &http.Server{Addr: addr, Handler: s.mux, ReadHeaderTimeout: 5 * time.Second}
	return s
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	log.Printf("%s %s", r.Method, r.URL.Path)
	fmt.Fprintln(w, "hello")
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

// Run serves until the listener fails or Shutdown is called.
func (s *Server) Run() error {
	err := s.http.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

// Shutdown stops accepting requests and waits for the running ones.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.http.Shutdown(ctx)
}

// Routes lists the paths the server answers, for the docs.
func Routes() []string {
	return []string{
		"/",
		"/healthz",
	}
}

// Version is reported by the index page.
const Version = "1.2.0"

// MaxBody caps request bodies.
const MaxBody = 1 << 20

// DefaultAddr is used when no address is configured.
const DefaultAddr = ":8080"
`

const serverWork = `package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

// Server answers the API.
type Server struct {
	mux  *http.ServeMux
	addr string
	http *http.Server
	log  *slog.Logger
}

// New returns a server listening on addr, logging to logger.
func New(addr string, logger *slog.Logger) *Server {
	s := &Server{mux: http.NewServeMux(), addr: addr, log: logger}
	s.mux.HandleFunc("/", s.index)
	s.mux.HandleFunc("/healthz", s.health)
	s.http = &http.Server{Addr: addr, Handler: s.mux, ReadHeaderTimeout: 5 * time.Second}
	return s
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	s.log.Info("request", "method", r.Method, "path", r.URL.Path)
	fmt.Fprintln(w, "hello, world")
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

// Run serves until the listener fails or Shutdown is called.
func (s *Server) Run() error {
	err := s.http.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

// Routes lists the paths the server answers, for the docs.
func Routes() []string {
	return []string{
		"/",
		"/healthz",
	}
}

// Version is reported by the index page.
const Version = "1.3.0"

// MaxBody caps request bodies.
const MaxBody = 1 << 20

// DefaultAddr is used when no address is configured.
const DefaultAddr = ":8080"
`

const configBase = `package server

import "time"

// Config is the server's configuration.
type Config struct {
	Port    int
	Timeout time.Duration
}

// Default returns the built-in configuration.
func Default() Config {
	return Config{
		Port:    8080,
		Timeout: 10 * time.Second,
	}
}

// Addr is the listen address.
func (c Config) Addr() string {
	return ":" + itoa(c.Port)
}

// Valid reports whether the configuration can be used.
func (c Config) Valid() bool {
	return c.Port > 0
}
`

const configFeature = `package server

import (
	"os"
	"strconv"
	"time"
)

// Config is the server's configuration.
type Config struct {
	Port    int
	Timeout time.Duration
}

// Default returns the configuration from the environment.
func Default() Config {
	port, _ := strconv.Atoi(os.Getenv("PORT"))
	return Config{
		Port:    port,
		Timeout: envDuration("TIMEOUT", 10*time.Second),
	}
}

// Addr is the listen address.
func (c Config) Addr() string {
	return ":" + itoa(c.Port)
}

// Valid reports whether the configuration can be used.
func (c Config) Valid() bool {
	return c.Port > 0 && c.Port < 65536
}
`

const configMain = `package server

import "time"

// Config is the server's configuration.
type Config struct {
	Port    int
	Timeout time.Duration
}

// Default returns the built-in configuration.
func Default() Config {
	return Config{
		Port:    8080,
		Timeout: 30 * time.Second,
	}
}

// Addr is the listen address.
func (c Config) Addr() string {
	return ":" + itoa(c.Port)
}

// Valid reports whether the configuration can be used.
func (c Config) Valid() bool {
	return c.Port > 0 && c.Timeout > 0
}
`

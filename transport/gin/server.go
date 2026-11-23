// Package gintransport integrates Gin handlers with Tenon's application lifecycle.
package gintransport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/peterydd/tenon/app"
)

// ServerConfig controls listener binding and HTTP timeouts.
type ServerConfig struct {
	Addr              string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
}

// Server owns an HTTP listener and implements Tenon's lifecycle contracts.
type Server struct {
	config   ServerConfig
	server   *http.Server
	mu       sync.RWMutex
	listener net.Listener
	started  bool
}

// NewServer validates cfg and constructs a server for handler.
func NewServer(handler http.Handler, cfg ServerConfig) (*Server, error) {
	if handler == nil {
		return nil, errors.New("HTTP handler must not be nil")
	}
	if strings.TrimSpace(cfg.Addr) == "" {
		return nil, errors.New("HTTP address must not be empty")
	}
	for name, timeout := range map[string]time.Duration{
		"read header": cfg.ReadHeaderTimeout,
		"read":        cfg.ReadTimeout,
		"write":       cfg.WriteTimeout,
		"idle":        cfg.IdleTimeout,
	} {
		if timeout < 0 {
			return nil, fmt.Errorf("HTTP %s timeout must not be negative: %s", name, timeout)
		}
	}
	return &Server{
		config: cfg,
		server: &http.Server{
			Addr:              cfg.Addr,
			Handler:           handler,
			ReadHeaderTimeout: cfg.ReadHeaderTimeout,
			ReadTimeout:       cfg.ReadTimeout,
			WriteTimeout:      cfg.WriteTimeout,
			IdleTimeout:       cfg.IdleTimeout,
		},
	}, nil
}

// Name identifies the component in lifecycle errors.
func (s *Server) Name() string { return "http-server" }

// Start binds the configured address without starting the serving loop.
func (s *Server) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("HTTP server already started")
	}
	listener, err := net.Listen("tcp", s.config.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", s.config.Addr, err)
	}
	s.listener = listener
	s.started = true
	return nil
}

// Run serves the bound listener until Stop closes the server.
func (s *Server) Run(context.Context) error {
	s.mu.RLock()
	listener := s.listener
	s.mu.RUnlock()
	if listener == nil {
		return errors.New("HTTP server must be started before Run")
	}
	if err := s.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
		return fmt.Errorf("serve HTTP: %w", err)
	}
	return nil
}

// Stop gracefully shuts down active connections within ctx.
func (s *Server) Stop(ctx context.Context) error {
	s.mu.RLock()
	listener := s.listener
	s.mu.RUnlock()
	if listener == nil {
		return nil
	}
	shutdownErr := s.server.Shutdown(ctx)
	closeErr := listener.Close()
	s.mu.Lock()
	if s.listener == listener {
		s.listener = nil
	}
	s.mu.Unlock()
	var result error
	if shutdownErr != nil {
		result = errors.Join(result, fmt.Errorf("shutdown HTTP: %w", shutdownErr))
	}
	if closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
		result = errors.Join(result, fmt.Errorf("close HTTP listener: %w", closeErr))
	}
	return result
}

// Addr returns the bound listener address after Start and the configured address before it.
func (s *Server) Addr() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.listener != nil {
		return s.listener.Addr().String()
	}
	return s.config.Addr
}

var _ app.Component = (*Server)(nil)
var _ app.Runner = (*Server)(nil)

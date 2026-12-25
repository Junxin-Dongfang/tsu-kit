package metrics

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Server exposes a registry on a standalone /metrics HTTP listener.
type Server struct {
	addr string
	reg  *Registry

	mu       sync.Mutex
	listener net.Listener
	server   *http.Server
	err      error
	done     chan struct{}
	listen   func(network, address string) (net.Listener, error)
}

// NewServer returns a due component for services that do not own an HTTP port.
func NewServer(addr string, reg *Registry) *Server {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		addr = ":9091"
	}
	if reg == nil {
		reg = Init(Config{Namespace: defaultNamespace, Service: "unknown"})
	}
	return &Server{addr: addr, reg: reg}
}

func (s *Server) Name() string { return "observability-metrics" }

func (s *Server) Init() {}

// Start binds the configured TCP address and serves /metrics in the background.
// Listen and serve errors are logged and recorded for Err instead of terminating the process.
func (s *Server) Start() {
	mux := http.NewServeMux()
	mux.Handle("/metrics", s.reg.PromHandler())
	server := &http.Server{
		Addr:              s.addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	s.mu.Lock()
	listen := s.listen
	s.mu.Unlock()
	if listen == nil {
		listen = net.Listen
	}
	listener, err := listen("tcp", s.addr)
	if err != nil {
		s.setErr(err)
		log.Printf("metrics server listen %s: %v", s.addr, err)
		return
	}

	listenAddr := listener.Addr().String()
	done := make(chan struct{})
	s.mu.Lock()
	s.listener = listener
	s.server = server
	s.err = nil
	s.done = done
	s.mu.Unlock()

	go func() {
		defer close(done)
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.setErr(err)
			log.Printf("metrics server serve %s: %v", listenAddr, err)
		}
	}()
}

// Err returns the last listen or serve error recorded by Start, or nil if none occurred.
func (s *Server) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *Server) setErr(err error) {
	s.mu.Lock()
	s.err = err
	s.mu.Unlock()
}

func (s *Server) Close() {
	s.mu.Lock()
	server := s.server
	done := s.done
	s.mu.Unlock()
	if server == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = server.Shutdown(ctx)
	if done != nil {
		<-done
	}
}

func (s *Server) Destroy() { s.Close() }

func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil {
		return s.listener.Addr().String()
	}
	return s.addr
}

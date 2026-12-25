package metrics

import (
	"bytes"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestServerMetricsEndpointReturnsPromText(t *testing.T) {
	resetForTest()
	reg := Init(Config{Namespace: "tsu", Service: "server-test"})
	reg.nodeCalls.WithLabelValues("server-test", "1001", "ok").Inc()

	server := NewServer("127.0.0.1:0", reg)
	server.Start()
	t.Cleanup(server.Close)

	res, err := http.Get("http://" + server.Addr() + "/metrics")
	if err != nil {
		t.Fatalf("get metrics: %v", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	text := string(body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d body=%s", res.StatusCode, text)
	}
	for _, needle := range []string{
		"# HELP tsu_go_goroutines",
		"tsu_node_route_calls_total",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("metrics response missing %q:\n%s", needle, text)
		}
	}
}

func TestServerLifecycleDefaults(t *testing.T) {
	resetForTest()
	server := NewServer("", nil)
	if server.Name() != "observability-metrics" {
		t.Fatalf("unexpected name: %s", server.Name())
	}
	server.Init()
	if server.Addr() != ":9091" {
		t.Fatalf("default addr = %s, want :9091", server.Addr())
	}
	server.Close()
	server.Destroy()
}

func TestServerStartListenFailureRecordsErrorWithoutExiting(t *testing.T) {
	resetForTest()
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy port: %v", err)
	}
	defer occupied.Close()

	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origOut)

	server := NewServer(occupied.Addr().String(), Init(Config{Namespace: "tsu", Service: "listen-fail"}))
	server.Start()
	defer server.Close()

	if server.Err() == nil {
		t.Fatal("expected non-nil listen error")
	}
	if !strings.Contains(logBuf.String(), "metrics server listen") {
		t.Fatalf("unexpected log output: %q", logBuf.String())
	}
}

type failingAcceptListener struct {
	addr net.Addr
	err  error
}

func (l failingAcceptListener) Accept() (net.Conn, error) { return nil, l.err }
func (l failingAcceptListener) Close() error              { return nil }
func (l failingAcceptListener) Addr() net.Addr            { return l.addr }

func TestServerStartServeFailureRecordsErrorWithoutExiting(t *testing.T) {
	resetForTest()
	serveErr := errors.New("accept boom")

	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origOut)

	server := NewServer("127.0.0.1:0", Init(Config{Namespace: "tsu", Service: "serve-fail"}))
	server.listen = func(string, string) (net.Listener, error) {
		return failingAcceptListener{
			addr: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 19091},
			err:  serveErr,
		}, nil
	}
	server.Start()
	defer server.Close()

	server.mu.Lock()
	done := server.done
	server.mu.Unlock()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for serve goroutine to exit")
	}

	if !errors.Is(server.Err(), serveErr) {
		t.Fatalf("server.Err() = %v, want %v", server.Err(), serveErr)
	}
	if !strings.Contains(logBuf.String(), "metrics server serve") {
		t.Fatalf("unexpected log output: %q", logBuf.String())
	}
}

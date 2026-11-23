package gintransport_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	gintransport "github.com/peterydd/tenon/transport/gin"
)

func TestServerStopBeforeRunReleasesListener(t *testing.T) {
	server, err := gintransport.NewServer(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
		gintransport.ServerConfig{Addr: "127.0.0.1:0"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	address := server.Addr()
	if err := server.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatalf("listener was not released: %v", err)
	}
	listener.Close()
}

func TestServerServesAndStopsGracefully(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/ping", func(c *gin.Context) { c.String(http.StatusOK, "pong") })
	server, err := gintransport.NewServer(router, gintransport.ServerConfig{
		Addr:              "127.0.0.1:0",
		ReadHeaderTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	runErr := make(chan error, 1)
	go func() { runErr <- server.Run(context.Background()) }()

	response, err := http.Get("http://" + server.Addr() + "/ping")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || string(body) != "pong" {
		t.Fatalf("response = %d %q", response.StatusCode, body)
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := server.Stop(stopCtx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not return after Stop()")
	}
}

func TestServerRejectsInvalidConfiguration(t *testing.T) {
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tests := []struct {
		name string
		cfg  gintransport.ServerConfig
	}{
		{name: "empty address", cfg: gintransport.ServerConfig{}},
		{name: "negative read header timeout", cfg: gintransport.ServerConfig{Addr: ":8080", ReadHeaderTimeout: -1}},
		{name: "negative read timeout", cfg: gintransport.ServerConfig{Addr: ":8080", ReadTimeout: -1}},
		{name: "negative write timeout", cfg: gintransport.ServerConfig{Addr: ":8080", WriteTimeout: -1}},
		{name: "negative idle timeout", cfg: gintransport.ServerConfig{Addr: ":8080", IdleTimeout: -1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := gintransport.NewServer(handler, tc.cfg); err == nil {
				t.Fatal("NewServer() error = nil")
			}
		})
	}
	if _, err := gintransport.NewServer(nil, gintransport.ServerConfig{Addr: ":8080"}); err == nil {
		t.Fatal("NewServer(nil) error = nil")
	}
}

func TestServerRunBeforeStartReturnsError(t *testing.T) {
	server, err := gintransport.NewServer(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
		gintransport.ServerConfig{Addr: "127.0.0.1:0"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Run(context.Background()); err == nil {
		t.Fatal("Run() error = nil before Start()")
	}
}

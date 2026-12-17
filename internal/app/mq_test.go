package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http/httptest"
	"testing"
	"time"
)

// startTLSEcho runs a TLS echo server presenting httptest's certificate (valid for "example.com") and
// reports the SNI each client sent.
func startTLSEcho(t *testing.T) (addr string, roots *x509.CertPool, sni <-chan string) {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	srv.StartTLS() // only to obtain a certificate and its pool
	cert := srv.TLS.Certificates[0]
	roots = x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	srv.Close()

	names := make(chan string, 4)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			names <- h.ServerName
			return nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	return ln.Addr().String(), roots, names
}

func startBridge(t *testing.T, upstream string, cfg *tls.Config) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- serveTLSBridge(ctx, ln, upstream, cfg) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serveTLSBridge: %v", err)
		}
	})
	return ln.Addr().String()
}

func TestServeTLSBridgeRoundTripsWithSNI(t *testing.T) {
	upstream, roots, sni := startTLSEcho(t)
	addr := startBridge(t, upstream, &tls.Config{ServerName: "example.com", RootCAs: roots})

	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	msg := []byte("AMQP\x00\x00\x09\x01")
	if _, err := c.Write(msg); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(c, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != string(msg) {
		t.Errorf("echo = %q, want %q", got, msg)
	}
	if name := <-sni; name != "example.com" {
		t.Errorf("SNI = %q, want example.com", name)
	}
}

func TestServeTLSBridgeRejectsWrongHostname(t *testing.T) {
	upstream, roots, _ := startTLSEcho(t)
	addr := startBridge(t, upstream, &tls.Config{ServerName: "broker.invalid", RootCAs: roots})

	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("read after failed verification = %v, want EOF", err)
	}
}

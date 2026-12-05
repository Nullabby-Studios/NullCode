package nullcode

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// --- sandbox parsing --------------------------------------------------------

func TestParseSandboxTarget(t *testing.T) {
	cases := []struct {
		in                         string
		user, host, port, wantFail string
	}{
		{in: "alice@example.com", user: "alice", host: "example.com"},
		{in: "example.com", host: "example.com"},
		{in: "alice@example.com:2222", user: "alice", host: "example.com", port: "2222"},
		{in: "example.com:22", host: "example.com"}, // default port is dropped
		{in: "[2001:db8::1]", host: "2001:db8::1"},
		{in: "[2001:db8::1]:2200", host: "2001:db8::1", port: "2200"},
		{in: "ssh://bob@host/", user: "bob", host: "host"},
		{in: "", wantFail: "empty"},
		{in: "host:abc", wantFail: "port"},
		{in: "host:0", wantFail: "port"},
		{in: "host:99999", wantFail: "port"},
		{in: "alice@", wantFail: "missing"},
		{in: "[bad", wantFail: "unclosed"},
	}
	for _, c := range cases {
		user, host, port, err := parseSandboxTarget(c.in)
		if c.wantFail != "" {
			if err == nil {
				t.Fatalf("parseSandboxTarget(%q) = %q,%q,%q, want failure", c.in, user, host, port)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(c.wantFail)) {
				t.Fatalf("parseSandboxTarget(%q) error %q, want mentioning %q", c.in, err, c.wantFail)
			}
			continue
		}
		if err != nil {
			t.Fatalf("parseSandboxTarget(%q): %v", c.in, err)
		}
		if user != c.user || host != c.host || port != c.port {
			t.Fatalf("parseSandboxTarget(%q) = %q,%q,%q, want %q,%q,%q", c.in, user, host, port, c.user, c.host, c.port)
		}
	}
}

func TestSandboxSpecTarget(t *testing.T) {
	cases := []struct {
		spec SandboxSpec
		want string
	}{
		{SandboxSpec{User: "a", Host: "h"}, "a@h"},
		{SandboxSpec{User: "a", Host: "h", Port: "2222"}, "a@h:2222"},
		{SandboxSpec{Host: "2001:db8::2"}, "[2001:db8::2]"},
		{SandboxSpec{User: "a", Host: "h", Port: "22"}, "a@h"},
	}
	for _, c := range cases {
		if got := c.spec.Target(); got != c.want {
			t.Fatalf("Target() = %q, want %q", got, c.want)
		}
	}
}

func TestSandboxLoadKeyWithPassphrase(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("hunter2"))
	if err != nil {
		t.Skipf("MarshalPrivateKeyWithPassphrase unavailable: %v", err)
	}
	path := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewSandbox(SandboxSpec{KeyPath: path, Password: "hunter2"})
	key, err := s.loadKey()
	if err != nil {
		t.Fatalf("loadKey with passphrase: %v", err)
	}
	if key == nil {
		t.Fatal("no signer returned")
	}
	s.spec.Password = ""
	if _, err := s.loadKey(); err == nil {
		t.Fatal("expected passphrase-missing error without password")
	}
}

func TestSandboxRunUnreachable(t *testing.T) {
	// Bind a listener, close it, and dial the now-closed port: instant
	// connection refused, no auth involved.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no spare port: %v", err)
	}
	port := fmt.Sprintf("%d", l.Addr().(*net.TCPAddr).Port)
	if err := l.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	s := NewSandbox(SandboxSpec{Host: "127.0.0.1", Port: port})
	body, status := s.Run(context.Background(), 5e9, 0, "echo hi", nil)
	if status != "error" {
		t.Fatalf("status = %q, want error (body %q)", status, body)
	}
	if body == "" {
		t.Fatal("error body should describe the failure")
	}
}

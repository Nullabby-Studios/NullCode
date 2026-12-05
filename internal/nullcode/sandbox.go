// Package nullcode — the SSH sandbox: routes ⟦exec⟧ (and shell actions) to a
// remote machine over an ssh connection, authenticated with a private key,
// a password, or the local ssh-agent.
package nullcode

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// SandboxSpec describes an ssh sandbox: where to connect and how to
// authenticate. KeyPath and Password are optional; when neither is set the
// agent tries the local ssh-agent and the default ~/.ssh identity files.
type SandboxSpec struct {
	User     string `json:"user,omitempty"`
	Host     string `json:"host,omitempty"`
	Port     string `json:"port,omitempty"`
	KeyPath  string `json:"key_path,omitempty"`
	Password string `json:"password,omitempty"` // login password or key passphrase
	Dir      string `json:"dir,omitempty"`      // remote working dir; empty = home
}

// Target renders the spec as a "user@host:port" connection string (minus the
// default port, minus secrets).
func (s SandboxSpec) Target() string {
	host := s.Host
	if ip := net.ParseIP(s.Host); ip != nil && strings.Contains(s.Host, ":") {
		host = "[" + s.Host + "]"
	}
	addr := host
	if s.Port != "" && s.Port != "22" {
		addr = host + ":" + s.Port
	}
	if s.User != "" {
		addr = s.User + "@" + addr
	}
	return addr
}

// label is the short footer/status tag for the sandbox.
func (s SandboxSpec) label() string {
	lbl := s.Target()
	if lbl == "" {
		return "sandbox"
	}
	return "sandbox " + lbl
}

// Expand tilde and environment markers in a key path.
func expandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~" {
		home, err := os.UserHomeDir()
		if err == nil {
			return home
		}
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// parseSandboxTarget parses a connection spec like:
//
//	user@host          user defaults to the local username or root
//	user@host:port     non-default port
//	host               no user
//	[::1]:2222         bracketed IPv6 (required for bare v6 addresses)
//
// returning the user, host and port (port "" means the ssh default, 22).
func parseSandboxTarget(spec string) (user, host, port string, err error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", "", "", errors.New("empty connection — use user@host[:port]")
	}
	// Strip a scheme if pasted from elsewhere.
	spec = strings.TrimPrefix(strings.TrimPrefix(spec, "ssh://"), "ssh:")
	spec = strings.TrimSuffix(spec, "/")
	if i := strings.Index(spec, "@"); i >= 0 {
		user, spec = spec[:i], spec[i+1:]
		if user == "" {
			return "", "", "", errors.New("missing user before '@'")
		}
	}
	// Bracketed IPv6 or host with optional port.
	if strings.HasPrefix(spec, "[") {
		rb := strings.Index(spec, "]")
		if rb < 0 {
			return "", "", "", errors.New("unclosed '[host]' — use [ipv6][:port]")
		}
		host = spec[1:rb]
		rest := spec[rb+1:]
		if rest != "" {
			if !strings.HasPrefix(rest, ":") {
				return "", "", "", errors.New("unexpected text after ']'")
			}
			port = rest[1:]
		}
	} else if h, p, e := net.SplitHostPort(spec); e == nil {
		host, port = h, p
	} else {
		host = spec
	}
	host = strings.TrimPrefix(host, "ssh.")
	if host == "" {
		return "", "", "", errors.New("missing host")
	}
	if port == "22" {
		// Normalize the ssh default away; Target() hides it either way.
		port = ""
	}
	if port != "" {
		n := 0
		for _, r := range port {
			if r < '0' || r > '9' {
				return "", "", "", fmt.Errorf("bad port %q", port)
			}
			n = n*10 + int(r-'0')
			if n > 65535 {
				return "", "", "", fmt.Errorf("bad port %q", port)
			}
		}
		if n < 1 {
			return "", "", "", fmt.Errorf("bad port %q", port)
		}
	}
	return user, host, port, nil
}

// hostKeyFingerprint formats a host public key as a "SHA256:…" fingerprint.
func hostKeyFingerprint(key ssh.PublicKey) string {
	if key == nil {
		return ""
	}
	sum := sha256.Sum256(key.Marshal())
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// Sandbox holds the ssh connection backing a SandboxSpec: the client is
// dialed lazily (on first exec) and re-dialed automatically when the
// connection drops. It is safe for concurrent use.
type Sandbox struct {
	spec   SandboxSpec
	client *ssh.Client
	mu     sync.Mutex
}

// NewSandbox returns an unconnected sandbox for the spec; the connection is
// established on first use.
func NewSandbox(spec SandboxSpec) *Sandbox {
	spec.KeyPath = expandHome(spec.KeyPath)
	return &Sandbox{spec: spec}
}

// Spec returns a copy of the sandbox specification.
func (s *Sandbox) Spec() SandboxSpec {
	if s == nil {
		return SandboxSpec{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spec
}

// Close tears down the connection, if any.
func (s *Sandbox) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	c := s.client
	s.client = nil
	s.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}

// authMethods builds the authentication chain for the spec: explicit key,
// login password, keyboard-interactive (answering with the password), then
// the local ssh-agent and default identity files.
func (s *Sandbox) authMethods(signers []ssh.Signer) []ssh.AuthMethod {
	var methods []ssh.AuthMethod
	if s.spec.KeyPath != "" {
		methods = append(methods, ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			k, err := s.loadKey()
			if err != nil {
				return nil, err
			}
			return []ssh.Signer{k}, nil
		}))
	}
	if s.spec.Password != "" {
		pw := s.spec.Password
		methods = append(methods, ssh.Password(pw))
		methods = append(methods, ssh.KeyboardInteractive(func(name, instr string, qs []string, ech []bool) ([]string, error) {
			ans := make([]string, len(qs))
			for i := range qs {
				ans[i] = pw
			}
			return ans, nil
		}))
	}
	if len(signers) > 0 {
		methods = append(methods, ssh.PublicKeys(signers...))
	}
	return methods
}

// loadKey reads the explicit private key for the spec.
func (s *Sandbox) loadKey() (ssh.Signer, error) {
	path := s.spec.KeyPath
	if path == "" {
		return nil, errors.New("no key configured")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := ssh.ParsePrivateKey(data)
	if err == nil {
		return key, nil
	}
	var pe *ssh.PassphraseMissingError
	if errors.As(err, &pe) {
		if s.spec.Password != "" {
			key, err = ssh.ParsePrivateKeyWithPassphrase(data, []byte(s.spec.Password))
			if err == nil {
				return key, nil
			}
			return nil, fmt.Errorf("wrong passphrase for %s", path)
		}
		return nil, fmt.Errorf("%s is encrypted — set a password to unlock it", path)
	}
	return nil, err
}

// defaultSigners collects signers from the local ssh-agent and the usual
// ~/.ssh identity files, skipping unreadable ones.
func defaultSigners() []ssh.Signer {
	var out []ssh.Signer
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		if conn, err := net.Dial("unix", sock); err == nil {
			ac := agent.NewClient(conn)
			if ss, err := ac.Signers(); err == nil {
				out = append(out, ss...)
			}
		}
	}
	home, err := os.UserHomeDir()
	if err == nil {
		for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
			data, err := os.ReadFile(filepath.Join(home, ".ssh", name))
			if err != nil {
				continue
			}
			if key, err := ssh.ParsePrivateKey(data); err == nil {
				out = append(out, key)
			}
		}
	}
	return out
}

// dial establishes the ssh connection. The host key is accepted on sight and
// its fingerprint returned for the user to verify (TOFU; never verified
// against known_hosts).
func (s *Sandbox) dial() (fp string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != nil {
		return "", nil
	}
	spec := s.spec
	port := spec.Port
	if port == "" {
		port = "22"
	}
	var serverKey ssh.PublicKey
	cb := func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		serverKey = key
		return nil // trust on first use; the fingerprint is disclosed below
	}
	cfg := &ssh.ClientConfig{
		User:            spec.User,
		Auth:            s.authMethods(defaultSigners()),
		HostKeyCallback: cb,
		Timeout:         10 * time.Second,
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(spec.Host, port), cfg.Timeout)
	if err != nil {
		return "", err
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, net.JoinHostPort(spec.Host, port), cfg)
	if err != nil {
		_ = conn.Close()
		return "", err
	}
	s.client = ssh.NewClient(c, chans, reqs)
	return hostKeyFingerprint(serverKey), nil
}

// ensure connects (once) and returns the live client, transparently
// re-dialing when a previous connection died.
func (s *Sandbox) ensure(ctx context.Context) (*ssh.Client, error) {
	if _, err := s.dial(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	c := s.client
	s.mu.Unlock()
	if c == nil {
		return nil, errors.New("no sandbox connection")
	}
	return c, nil
}

// execError wraps ssh handshake failures with a clearer hint.
func friendlySSHErr(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "unable to authenticate"), strings.Contains(msg, "no supported methods remain"):
		return fmt.Errorf("authentication failed (check user, key and password): %v", err)
	}
	return err
}

// Run executes cmdline on the remote machine (merged stdout/stderr) and
// returns the combined output and the exit status: "exit=0", "exit=N",
// "timeout" or "error" — the same vocabulary as local exec. Output streams
// live through onOutput (nil = silent) and is truncated at limit bytes.
func (s *Sandbox) Run(parent context.Context, timeout time.Duration, limit int, cmdline string, onOutput func(string)) (body string, status string) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	client, err := s.ensure(ctx)
	if err != nil {
		return friendlySSHErr(err).Error(), "error"
	}
	sess, err := client.NewSession()
	if err != nil {
		// Stale connection: drop it and retry once with a fresh dial.
		s.Close()
		if client, err = s.ensure(ctx); err != nil {
			return friendlySSHErr(err).Error(), "error"
		}
		if sess, err = client.NewSession(); err != nil {
			return err.Error(), "error"
		}
	}
	defer sess.Close()

	remote := cmdline
	prelude := "NO_COLOR=1 TERM=dumb CLICOLOR=0 GIT_TERMINAL_PROMPT=0; export NO_COLOR TERM CLICOLOR GIT_TERMINAL_PROMPT;"
	if d := s.Spec().Dir; d != "" {
		prelude += " cd " + shellQuote(d) + " || cd ~;"
	}
	// Merge stderr into stdout server-side, so output interleaving matches
	// the local `2>&1` behaviour.
	remote = prelude + " { " + remote + "\n} 2>&1"

	w := &captureWriter{limit: limit, displayLimit: limit, onOutput: onOutput}
	sess.Stdout = w
	sess.Stderr = w
	// x/crypto/ssh's Session has no context-aware Run here; cancel closes the
	// session, which terminates the remote command.
	done := make(chan error, 1)
	go func() { done <- sess.Run(remote) }()
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = sess.Close()
		<-done
		err = ctx.Err()
	}

	status = "exit=0"
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		status = "timeout"
	case errors.Is(parent.Err(), context.Canceled), errors.Is(ctx.Err(), context.Canceled):
		status = "canceled"
	case err != nil:
		if ee, ok := err.(*ssh.ExitError); ok {
			status = fmt.Sprintf("exit=%d", ee.ExitStatus())
		} else {
			// Transport-level failure surfaces the reason; the connection is
			// dropped so the next run re-dials.
			s.Close()
			return err.Error(), "error"
		}
	}
	body = w.buf.String()
	if w.total > len(body) {
		body += fmt.Sprintf("\n…[output truncated: %d of %d bytes shown]…", len(body), w.total)
	}
	if strings.TrimSpace(body) == "" {
		body = "(no output)"
	}
	return strings.TrimRight(body, "\n"), status
}

// shellQuote quotes a word for POSIX shells.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

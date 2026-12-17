// Package sshx is a tiny SSH client used to drive libvirt hosts and the
// provisioned preview VMs. It supports jumping through a host connection so the
// control plane never needs direct network access to the VM subnet.
package sshx

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// Client wraps one SSH connection.
type Client struct {
	client *ssh.Client
}

// Dial connects to host:port as user with the given private key.
func Dial(host string, port int, user, keyPath string) (*Client, error) {
	cfg, err := configFor(user, keyPath)
	if err != nil {
		return nil, err
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	c, err := ssh.Dial("tcp", addr, cfg)
	if err != nil {
		return nil, fmt.Errorf("ssh %s: %w", addr, err)
	}
	return &Client{client: c}, nil
}

// Jump opens a connection to addr through this client.
// jumpDialTimeout bounds the hop through the hypervisor. ssh.Client.Dial does not
// honour ClientConfig.Timeout, so without this a VM whose network is not up yet
// blocks the caller (and, when the caller is the poller, the whole reconcile
// loop) indefinitely.
const jumpDialTimeout = 20 * time.Second

func (c *Client) Jump(addr, user, keyPath string) (*Client, error) {
	cfg, err := configFor(user, keyPath)
	if err != nil {
		return nil, err
	}
	type result struct {
		client *Client
		err    error
	}
	done := make(chan result, 1)
	go func() {
		conn, err := c.client.Dial("tcp", addr)
		if err != nil {
			done <- result{nil, err}
			return
		}
		ncc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
		if err != nil {
			_ = conn.Close()
			done <- result{nil, err}
			return
		}
		done <- result{&Client{client: ssh.NewClient(ncc, chans, reqs)}, nil}
	}()
	select {
	case out := <-done:
		return out.client, out.err
	case <-time.After(jumpDialTimeout):
		return nil, fmt.Errorf("连接 %s 超时", addr)
	}
}

// Run executes a command and returns combined stdout+stderr.
func (c *Client) Run(cmd string) (string, error) {
	return c.RunInput(cmd, "")
}

// RunInput executes a command with stdin and returns combined stdout+stderr.
func (c *Client) RunInput(cmd, input string) (string, error) {
	session, err := c.client.NewSession()
	if err != nil {
		return "", err
	}
	defer session.Close()
	var buf bytes.Buffer
	session.Stdout = &buf
	session.Stderr = &buf
	if input != "" {
		session.Stdin = strings.NewReader(input)
	}
	// Merge the streams in the remote shell as well: docker writes its errors on
	// stderr and some of them were lost on the way, leaving failures with an
	// empty message that told the operator nothing.
	err = session.Run("{ " + cmd + "; } 2>&1")
	out := buf.String()
	if err != nil {
		return out, fmt.Errorf("command failed: %w: %s", err, strings.TrimSpace(out))
	}
	return out, nil
}

// RunScript pipes a bash script into a remote interpreter.
func (c *Client) RunScript(script string) (string, error) {
	session, err := c.client.NewSession()
	if err != nil {
		return "", err
	}
	defer session.Close()
	var buf bytes.Buffer
	session.Stdout = &buf
	session.Stderr = &buf
	session.Stdin = strings.NewReader(script)
	err = session.Run("bash -s")
	out := buf.String()
	if err != nil {
		return out, fmt.Errorf("script failed: %w: %s", err, strings.TrimSpace(out))
	}
	return out, nil
}

// WriteFile writes content to a remote path without quoting hazards.
func (c *Client) WriteFile(path, content string) error {
	encoded := base64.StdEncoding.EncodeToString([]byte(content))
	dir := path[:strings.LastIndex(path, "/")]
	cmd := fmt.Sprintf("mkdir -p '%s' && printf '%%s' '%s' | base64 -d > '%s'", dir, encoded, path)
	_, err := c.Run(cmd)
	return err
}

// Close closes the connection.
func (c *Client) Close() error { return c.client.Close() }

// Shell is an interactive session on the remote host, used by the web terminal.
type Shell struct {
	session *ssh.Session
	stdin   io.WriteCloser
	stdout  io.Reader
}

// Shell allocates a PTY and starts an interactive shell.
func (c *Client) Shell(term string, rows, cols int) (*Shell, error) {
	session, err := c.client.NewSession()
	if err != nil {
		return nil, err
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("stdin pipe: %w", err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := session.RequestPty(term, rows, cols, modes); err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("request pty: %w", err)
	}
	if err := session.Shell(); err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("start shell: %w", err)
	}
	return &Shell{session: session, stdin: stdin, stdout: stdout}, nil
}

// Read returns what the shell printed.
func (s *Shell) Read(p []byte) (int, error) { return s.stdout.Read(p) }

// Write forwards keystrokes to the shell.
func (s *Shell) Write(p []byte) (int, error) { return s.stdin.Write(p) }

// Resize tells the remote PTY about a new window size.
func (s *Shell) Resize(rows, cols int) error { return s.session.WindowChange(rows, cols) }

// Close ends the session.
func (s *Shell) Close() error { return s.session.Close() }

func configFor(user, keyPath string) (*ssh.ClientConfig, error) {
	key, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("read ssh key %s: %w", keyPath, err)
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("parse ssh key: %w", err)
	}
	return &ssh.ClientConfig{
		User:            user,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // hosts are provisioned by us
		Timeout:         15 * time.Second,
	}, nil
}

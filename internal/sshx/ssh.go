// Package sshx is a tiny SSH client used to drive libvirt hosts and the
// provisioned preview VMs. It supports jumping through a host connection so the
// control plane never needs direct network access to the VM subnet.
package sshx

import (
	"bytes"
	"encoding/base64"
	"fmt"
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
func (c *Client) Jump(addr, user, keyPath string) (*Client, error) {
	cfg, err := configFor(user, keyPath)
	if err != nil {
		return nil, err
	}
	conn, err := c.client.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	ncc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &Client{client: ssh.NewClient(ncc, chans, reqs)}, nil
}

// Run executes a command and returns combined stdout+stderr.
func (c *Client) Run(cmd string) (string, error) {
	session, err := c.client.NewSession()
	if err != nil {
		return "", err
	}
	defer session.Close()
	var buf bytes.Buffer
	session.Stdout = &buf
	session.Stderr = &buf
	err = session.Run(cmd)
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

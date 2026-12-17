// Package provider abstracts where preview VMs live. Only libvirt is
// implemented today; a Cockpit/other backend can be added behind this interface.
package provider

import (
	"context"
	"io"
)

// VMSpec describes the VM to create for one pull request.
type VMSpec struct {
	Name      string
	CPU       int
	MemoryMB  int
	DiskGB    int
	BaseImage string
	Network   string
	WorkDir   string
	UserData  string
	MetaData  string
	// SSHUser is the account created by cloud-init inside the VM.
	SSHUser string
	// SkipSSHWait makes Create stop as soon as the VM has a network lease. Agent
	// mode uses it: the in-VM agent reports back, so waiting for SSH would
	// reintroduce the very coupling the agent removes.
	SkipSSHWait bool
	// SSHKeyPath is the private key of this environment, used to reach the VM.
	// It is different from the key used to reach the libvirt host.
	SSHKeyPath string
}

// VM is the created virtual machine.
type VM struct {
	Name string
	IP   string
}

// Provider creates and destroys preview VMs.
type Provider interface {
	Create(ctx context.Context, spec VMSpec) (*VM, error)
	Destroy(ctx context.Context, name string) error
	// SSH returns a client connected to the VM, jumping through the host.
	SSH(ctx context.Context, name, ip, user, keyPath string) (SSHConn, error)
}

// SSHConn is the minimal command interface the deployer needs on a VM.
type SSHConn interface {
	Run(cmd string) (string, error)
	// RunInput feeds stdin to the command (used for docker login).
	RunInput(cmd, input string) (string, error)
	RunScript(script string) (string, error)
	WriteFile(path, content string) error
	// Shell opens an interactive shell (PTY) on the VM.
	Shell(term string, rows, cols int) (ShellConn, error)
	Close() error
}

// ShellConn is a duplex stream of an interactive shell.
type ShellConn interface {
	io.Reader
	io.Writer
	Resize(rows, cols int) error
	Close() error
}

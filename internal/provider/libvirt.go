package provider

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/internal/sshx"
)

// Libvirt provisions VMs on a libvirt host over SSH.
type Libvirt struct {
	Target  model.Target
	KeyPath string
}

// NewLibvirt builds a provider for one target.
func NewLibvirt(t model.Target, defaultKey string) *Libvirt {
	key := t.SSHKeyPath
	if key == "" {
		key = defaultKey
	}
	return &Libvirt{Target: t, KeyPath: key}
}

func (l *Libvirt) host(ctx context.Context) (*sshx.Client, error) {
	type result struct {
		c   *sshx.Client
		err error
	}
	ch := make(chan result, 1)
	go func() {
		c, err := sshx.Dial(l.Target.Host, l.Target.SSHPort, l.Target.SSHUser, l.KeyPath)
		ch <- result{c, err}
	}()
	select {
	case r := <-ch:
		return r.c, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Create provisions the VM and waits until it is reachable over SSH.
func (l *Libvirt) Create(ctx context.Context, spec VMSpec) (*VM, error) {
	host, err := l.host(ctx)
	if err != nil {
		return nil, err
	}
	defer host.Close()

	dir := strings.TrimRight(spec.WorkDir, "/") + "/" + spec.Name
	if _, err := host.Run(fmt.Sprintf("mkdir -p '%s'", dir)); err != nil {
		return nil, err
	}
	if err := host.WriteFile(dir+"/user-data", spec.UserData); err != nil {
		return nil, err
	}
	if err := host.WriteFile(dir+"/meta-data", spec.MetaData); err != nil {
		return nil, err
	}
	if _, err := host.Run(fmt.Sprintf("cloud-localds '%s/seed.iso' '%s/user-data' '%s/meta-data'", dir, dir, dir)); err != nil {
		return nil, fmt.Errorf("build cloud-init seed: %w", err)
	}

	firmwareCode := l.Target.FirmwareCode
	if firmwareCode == "" {
		firmwareCode = "/usr/share/AAVMF/AAVMF_CODE.fd"
	}
	firmwareVars := l.Target.FirmwareVars
	if firmwareVars == "" {
		firmwareVars = "/usr/share/AAVMF/AAVMF_VARS.fd"
	}
	boot := fmt.Sprintf(
		"loader=%s,loader_ro=yes,loader_type=pflash,loader_secure=no,nvram_template=%s",
		firmwareCode, firmwareVars)

	create := fmt.Sprintf(
		"virt-install --connect qemu:///system --name '%s' --memory %d --vcpus %d "+
			"--disk pool=default,size=%d,format=qcow2,bus=virtio,backing_store='%s' "+
			"--disk '%s/seed.iso',device=cdrom --import --os-variant ubuntu24.04 "+
			"--boot '%s' --network network='%s',model=virtio "+
			"--video none --graphics none --console pty,target_type=serial "+
			"--autostart --noautoconsole",
		spec.Name, spec.MemoryMB, spec.CPU, spec.DiskGB, spec.BaseImage,
		dir, boot, spec.Network)
	if out, err := host.Run(create); err != nil {
		return nil, fmt.Errorf("virt-install: %w: %s", err, out)
	}

	ip, err := waitForLease(ctx, host, spec.Network, spec.Name)
	if err != nil {
		return nil, err
	}
	vmKey := spec.SSHKeyPath
	if vmKey == "" {
		vmKey = l.KeyPath
	}
	if err := waitForSSH(ctx, host, ip, spec.SSHUser, vmKey); err != nil {
		return nil, err
	}
	return &VM{Name: spec.Name, IP: ip}, nil
}

// Destroy removes the VM and its storage.
func (l *Libvirt) Destroy(ctx context.Context, name string) error {
	host, err := l.host(ctx)
	if err != nil {
		return err
	}
	defer host.Close()
	script := fmt.Sprintf(`virsh -c qemu:///system destroy '%s' >/dev/null 2>&1 || true
virsh -c qemu:///system undefine '%s' --remove-all-storage --nvram >/dev/null 2>&1 || true
rm -rf '%s/%s'
echo done`, name, name, strings.TrimRight(l.Target.WorkDir, "/"), name)
	_, err = host.RunScript(script)
	return err
}

// SSH connects to the VM through the libvirt host.
func (l *Libvirt) SSH(ctx context.Context, name, ip, user, keyPath string) (SSHConn, error) {
	host, err := l.host(ctx)
	if err != nil {
		return nil, err
	}
	if keyPath == "" {
		keyPath = l.KeyPath
	}
	addr := net.JoinHostPort(ip, "22")
	c, err := host.Jump(addr, user, keyPath)
	if err != nil {
		host.Close()
		return nil, err
	}
	return &jumpConn{client: c, host: host}, nil
}

type jumpConn struct {
	client *sshx.Client
	host   *sshx.Client
}

func (j *jumpConn) Run(cmd string) (string, error)          { return j.client.Run(cmd) }
func (j *jumpConn) RunScript(script string) (string, error) { return j.client.RunScript(script) }
func (j *jumpConn) WriteFile(path, content string) error    { return j.client.WriteFile(path, content) }
func (j *jumpConn) Close() error {
	_ = j.client.Close()
	return j.host.Close()
}

var leaseIPPattern = regexp.MustCompile(`^(\d+\.\d+\.\d+\.\d+)/`)

func waitForLease(ctx context.Context, host *sshx.Client, network, name string) (string, error) {
	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}
		// A destroyed VM keeps its DHCP lease until it expires, and a rebuilt PR
		// VM reuses the same hostname. Matching on the hostname alone would hand
		// back the dead IP of the previous VM (and then burn the SSH timeout), so
		// match the MAC of the domain we just created instead.
		if mac := domainMAC(host, name); mac != "" {
			out, err := host.Run(fmt.Sprintf("virsh -c qemu:///system net-dhcp-leases %s 2>/dev/null", network))
			if err == nil {
				for _, line := range strings.Split(out, "\n") {
					tokens := strings.Fields(line)
					if len(tokens) < 6 || !strings.EqualFold(tokens[2], mac) {
						continue
					}
					if m := leaseIPPattern.FindStringSubmatch(tokens[4]); m != nil {
						return m[1], nil
					}
				}
			}
		}
		time.Sleep(5 * time.Second)
	}
	return "", fmt.Errorf("VM %s did not obtain a DHCP lease in time", name)
}

// domainMAC returns the MAC address of a domain's first interface.
func domainMAC(host *sshx.Client, name string) string {
	out, err := host.Run(fmt.Sprintf("virsh -c qemu:///system domiflist '%s' 2>/dev/null", name))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		tokens := strings.Fields(line)
		if len(tokens) >= 5 && strings.Count(tokens[4], ":") == 5 {
			return tokens[4]
		}
	}
	return ""
}

func waitForSSH(ctx context.Context, host *sshx.Client, ip, user, keyPath string) error {
	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		conn, err := host.Jump(net.JoinHostPort(ip, strconv.Itoa(22)), user, keyPath)
		if err == nil {
			_, runErr := conn.Run("echo ready")
			conn.Close()
			if runErr == nil {
				return nil
			}
		}
		time.Sleep(5 * time.Second)
	}
	return fmt.Errorf("VM %s did not accept SSH in time", ip)
}

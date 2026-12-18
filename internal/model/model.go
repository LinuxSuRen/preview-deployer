// Package model holds the persisted entities of preview-deployer.
package model

import "time"

// Roles.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// Deployment states.
const (
	StatusPending      = "pending"
	StatusProvisioning = "provisioning"
	StatusDeploying    = "deploying"
	StatusHealthy      = "healthy"
	StatusFailed       = "failed"
	StatusDestroying   = "destroying"
	StatusDestroyed    = "destroyed"
)

// VM lifecycle states.
const (
	VMStatusNone      = "none"
	VMStatusCreating  = "creating"
	VMStatusRunning   = "running"
	VMStatusFailed    = "failed"
	VMStatusDestroyed = "destroyed"
)

// Application lifecycle states.
const (
	AppStatusNone     = "none"
	AppStatusPending  = "pending"
	AppStatusApplying = "applying"
	AppStatusHealthy  = "healthy"
	AppStatusFailed   = "failed"
	AppStatusRemoved  = "removed"
)

// Environment sources.
const (
	SourcePR     = "pr"
	SourceBranch = "branch"
	SourceTag    = "tag"
)

// Deploy modes.
const (
	DeployModeCompose = "compose"
	// DeployModeAgent lets an in-VM agent pull the desired state and run compose
	// itself, so the control plane never needs to reach into the VM.
	DeployModeAgent = "agent"
)

// User is an operator of preview-deployer.
type User struct {
	ID           uint   `gorm:"primaryKey" json:"id"`
	Username     string `gorm:"uniqueIndex;size:64" json:"username"`
	PasswordHash string `json:"-"`
	// OIDCSubject is the provider's stable user id; Email is kept for display and
	// for matching an account that was created locally first.
	OIDCSubject string    `gorm:"size:191;index" json:"-"`
	Email       string    `gorm:"size:191" json:"email"`
	Role        string    `gorm:"size:16;default:user" json:"role"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Target is a VM provider endpoint, e.g. a libvirt host reachable over SSH.
type Target struct {
	ID         uint   `gorm:"primaryKey" json:"id"`
	Name       string `gorm:"size:128" json:"name"`
	Kind       string `gorm:"size:32;default:libvirt" json:"kind"`
	Host       string `gorm:"size:128" json:"host"`
	SSHUser    string `gorm:"size:64;default:deploy" json:"ssh_user"`
	SSHPort    int    `gorm:"default:22" json:"ssh_port"`
	SSHKeyPath string `gorm:"size:255" json:"ssh_key_path"`
	BaseImage  string `gorm:"size:255" json:"base_image"`
	Network    string `gorm:"size:64;default:default" json:"network"`
	// FirmwareCode/FirmwareVars point at UEFI firmware on the host. aarch64
	// hosts use AAVMF, x86 hosts use OVMF.
	FirmwareCode string `gorm:"size:255;default:/usr/share/AAVMF/AAVMF_CODE.fd" json:"firmware_code"`
	FirmwareVars string `gorm:"size:255;default:/usr/share/AAVMF/AAVMF_VARS.fd" json:"firmware_vars"`
	// SSHKeyPath is copied into preview VMs so the deployer can reach them.
	WorkDir   string    `gorm:"size:255;default:/home/deploy/preview-deployer" json:"work_dir"`
	Enabled   bool      `gorm:"default:true" json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Project is a GitHub repository watched for pull requests.
type Project struct {
	ID            uint   `gorm:"primaryKey" json:"id"`
	Name          string `gorm:"size:128" json:"name"`
	RepoFullName  string `gorm:"uniqueIndex;size:255" json:"repo_full_name"`
	WebhookSecret string `gorm:"size:128" json:"webhook_secret"`
	TargetID      uint   `json:"target_id"`
	DeployMode    string `gorm:"size:16;default:compose" json:"deploy_mode"`
	// ComposeFile is the path of docker-compose.yml inside the repository.
	ComposeFile string `gorm:"size:255;default:docker-compose.yml" json:"compose_file"`
	// ImageTagTemplate renders the tag shared by every image of the project.
	// A project may contain several images, so the deployer publishes the tag as
	// PREVIEW_TAG instead of hard coding one image reference.
	ImageTagTemplate string `gorm:"size:128;default:pr-{number}-{sha}" json:"image_tag_template"`
	// AppPort / AppPath describe what a reviewer opens. The health probe may live
	// on a different port than the application itself (an API vs a web UI), so
	// they are configured separately. AppPort 0 means "same as PreviewPort".
	AppPort int    `json:"app_port"`
	AppPath string `gorm:"size:255" json:"app_path"`
	// ImageTagEnv names the compose variable that receives the rendered image
	// tag. Empty means IMAGE_TAG; PREVIEW_TAG is always provided as well.
	ImageTagEnv string `gorm:"size:64" json:"image_tag_env"`
	// HTTPProxy is handed to the VM (system env, docker daemon and agent) so
	// images and compose services can reach the network behind a proxy.
	HTTPProxy string `gorm:"size:255" json:"http_proxy"`
	// NoProxy lists hosts that must bypass the proxy.
	NoProxy string `gorm:"size:255" json:"no_proxy"`
	// RegistryHost/User/Password let the VM pull from a private registry. The
	// password is stored encrypted (see service.SealSecret) and never returned.
	RegistryHost     string `gorm:"size:255" json:"registry_host"`
	RegistryUser     string `gorm:"size:255" json:"registry_user"`
	RegistryPassword string `gorm:"size:512" json:"-"`
	// RegistryConfigured is computed for API responses, not stored.
	RegistryConfigured bool `gorm:"-" json:"registry_configured"`
	// Labels is a comma separated list of pull request labels. When set, a PR
	// must carry every one of them before an environment is created, so a repo
	// can keep most PRs from consuming a VM. Empty means "no filtering".
	Labels string `gorm:"size:255" json:"labels"`
	// DeployLatestTag keeps one environment on the newest git tag, which is how a
	// release is previewed without a PR.
	DeployLatestTag bool `json:"deploy_latest_tag" gorm:"default:false"`
	// Branches is a comma separated list of branches that also get a preview
	// environment, rebuilt on every push. Pull requests are handled separately.
	Branches string `gorm:"size:512" json:"branches"`
	// PreviewPort is the host port the compose stack exposes.
	PreviewPort int       `gorm:"default:8080" json:"preview_port"`
	HealthPath  string    `gorm:"size:255;default:/healthz" json:"health_path"`
	CPU         int       `gorm:"default:2" json:"cpu"`
	MemoryMB    int       `gorm:"default:4096" json:"memory_mb"`
	DiskGB      int       `gorm:"default:40" json:"disk_gb"`
	Enabled     bool      `gorm:"default:true" json:"enabled"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Deployment is one preview environment bound to a pull request.
type Deployment struct {
	ID        uint `gorm:"primaryKey" json:"id"`
	ProjectID uint `json:"project_id"`
	PRNumber  int  `json:"pr_number"`
	// Source is "pr" for pull requests or "branch" for fixed branches.
	Source string `gorm:"size:16;default:pr" json:"source"`
	// Branch is the branch name of a branch environment; empty for PRs.
	Branch string `gorm:"size:255" json:"branch"`
	// RefKey identifies the environment inside one project: "pr:<n>" or
	// "branch:<name>". Active environments are unique on (project_id, ref_key),
	// which is what lets PRs and branches share one table.
	RefKey  string `gorm:"size:191" json:"ref_key"`
	HeadSHA string `gorm:"size:64" json:"head_sha"`
	HeadRef string `gorm:"size:255" json:"head_ref"`
	// HeadRepo is the fork the PR comes from; empty means the project repo.
	HeadRepo string `gorm:"size:255" json:"head_repo"`
	VMName   string `gorm:"size:128" json:"vm_name"`
	VMIP     string `gorm:"size:64" json:"vm_ip"`
	// VMStatus follows the machine, AppStatus follows the workload on it. The
	// overall Status is the operator facing summary of the two.
	VMStatus  string `gorm:"size:16" json:"vm_status"`
	AppStatus string `gorm:"size:16" json:"app_status"`
	// Agent fields drive the in-VM agent when the project deploys that way.
	// AgentToken authenticates the agent and is never exposed by the API.
	AgentToken    string     `gorm:"size:64" json:"-"`
	AgentRevision int        `json:"agent_revision"`
	AgentApplied  int        `json:"agent_applied"`
	AgentPhase    string     `gorm:"size:32" json:"agent_phase"`
	AgentMessage  string     `gorm:"size:512" json:"agent_message"`
	AgentSeenAt   *time.Time `json:"agent_seen_at"`
	// SSHKeyPath is the private key generated for this environment alone. It is
	// deleted together with the VM.
	SSHKeyPath  string     `gorm:"size:255" json:"-"`
	ImageRef    string     `gorm:"size:255" json:"image_ref"`
	Status      string     `gorm:"size:32" json:"status"`
	HealthURL   string     `gorm:"size:255" json:"health_url"`
	AppURL      string     `gorm:"size:255" json:"app_url"`
	Error       string     `gorm:"type:text" json:"error"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	DestroyedAt *time.Time `json:"destroyed_at"`
}

// Event records what happened, for the audit trail and the UI timeline.
type Event struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	Type         string    `gorm:"size:64;index" json:"type"`
	ProjectID    *uint     `json:"project_id"`
	DeploymentID *uint     `json:"deployment_id"`
	Message      string    `gorm:"size:512" json:"message"`
	Payload      string    `gorm:"type:text" json:"payload"`
	CreatedAt    time.Time `json:"created_at"`
}

// WebhookEndpoint receives outbound lifecycle events.
type WebhookEndpoint struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	URL       string    `gorm:"size:512" json:"url"`
	Secret    string    `gorm:"size:128" json:"-"`
	Events    string    `gorm:"size:255;default:*" json:"events"`
	Enabled   bool      `gorm:"default:true" json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Setting is a runtime-adjustable knob persisted across restarts, so operators
// can change it from the UI instead of editing the service environment.
type Setting struct {
	Key   string `gorm:"primaryKey;size:64"`
	Value string `gorm:"size:255"`
}

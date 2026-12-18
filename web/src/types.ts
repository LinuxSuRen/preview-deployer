export interface User {
  id: number
  username: string
  role: 'admin' | 'user'
}

export interface Target {
  id: number
  name: string
  kind: string
  host: string
  ssh_user: string
  ssh_port: number
  ssh_key_path: string
  base_image: string
  network: string
  firmware_code: string
  firmware_vars: string
  work_dir: string
  enabled: boolean
}

export interface Project {
  id: number
  name: string
  repo_full_name: string
  webhook_secret: string
  target_id: number
  deploy_mode: string
  compose_file: string
  image_tag_template: string
  image_tag_env: string
  http_proxy: string
  no_proxy: string
  registry_host: string
  registry_user: string
  registry_configured: boolean
  labels: string
  branches: string
  preview_port: number
  deploy_latest_tag: boolean
  app_port: number
  app_path: string
  health_path: string
  cpu: number
  memory_mb: number
  disk_gb: number
  enabled: boolean
}

export interface Deployment {
  id: number
  project_id: number
  repo_full_name: string
  pull_url: string
  has_key: boolean
  vm_status: string
  app_status: string
  agent_phase: string
  agent_message: string
  agent_revision: number
  agent_applied: number
  terminal_ready: boolean
  pr_number: number
  source: string
  branch: string
  ref_key: string
  head_sha: string
  head_ref: string
  vm_name: string
  vm_ip: string
  image_ref: string
  status: string
  health_url: string
  app_url: string
  error: string
  created_at: string
  destroyed_at: string | null
}

export interface EventItem {
  id: number
  type: string
  message: string
  project_id: number | null
  deployment_id: number | null
  created_at: string
}

export interface Page<T> {
  data: T[]
  total: number
  page: number
  page_size: number
}

export interface WebhookEndpoint {
  id: number
  url: string
  events: string
  enabled: boolean
}

export interface PollerStatus {
  poll_interval: string
  poll_enabled: boolean
  poll_running: boolean
  poll_last_run: string | null
  poll_last_error: string
  reclaim_on_failure: boolean
  image_cache_enabled: boolean
  image_cache_addr: string
  image_cache_mirror: string
  image_cache_status: string
  outbound_proxy: string
  outbound_proxy_set: boolean
  outbound_no_proxy: string
  oidc_enabled: boolean
  oidc_issuer: string
  oidc_client_id: string
  oidc_redirect_url: string
  oidc_admin_groups: string
  oidc_default_role: string
  oidc_secret_set: boolean
  oidc_insecure_skip_verify: boolean
  oidc_ca_pem: string
}

export interface CachedRepository {
  name: string
  tags: string[]
  tag_count: number
  size_bytes: number
}

export interface ImageCacheDetails {
  enabled: boolean
  running: boolean
  mirror: string
  uptime: string
  disk_bytes: number
  repositories: CachedRepository[]
  truncated: boolean
  error: string
}

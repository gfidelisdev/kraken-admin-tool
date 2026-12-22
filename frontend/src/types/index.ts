export interface MicrosoftSessionAccount {
  id: string;
  email: string;
  name: string;
  tenant_id?: string;
  source: "kraken_session";
}

export interface User {
  id: number;
  username: string;
  email: string;
  role: string;
  status: "active" | "pending" | "rejected" | string;
  otp_enabled?: boolean;
  created_at?: string;
  auth_provider?: "local" | "microsoft" | string;
  microsoft_account?: MicrosoftSessionAccount | null;
}

export interface OTPSetupResponse {
  secret: string;
  otpauth_url: string;
  otp_enabled: boolean;
}

export interface RecoverPasswordOTPPayload {
  username_or_email: string;
  code: string;
  new_password: string;
}

export interface PasswordResetRequest {
  id: number;
  user_id: number;
  username: string;
  email: string;
  note?: string;
  status: "pending" | "resolved" | "rejected" | string;
  resolved_by?: string;
  resolved_at?: string;
  created_at: string;
  updated_at: string;
}

export interface AuthResponse {
  token: string;
  user: User;
}

export interface SetupStatusResponse {
  needs_setup: boolean;
  allow_registration: boolean;
  runtime_mode: "kubernetes" | "docker" | string;
  microsoft_client_id?: string;
  microsoft_tenant_id?: string;
  secrets_preconfigured?: boolean;
  missing_env_secrets?: string[];
  timezone?: string;
  totp_clock_offset_seconds?: number;
  server_unix?: number;
}

export interface InitialSetupRequest {
  admin_username: string;
  admin_email: string;
  admin_password: string;
  allow_registration?: boolean;
  microsoft_client_id?: string;
  microsoft_tenant_id?: string;
  domains?: string[];
  ingress_enabled?: boolean;
  ingress_class_name?: string;
  jwt_secret?: string;
  encryption_key?: string;
  admin_recovery_key?: string;
  db_username?: string;
  db_password?: string;
  timezone?: string;
  totp_clock_offset_seconds?: number;
  client_unix_ms?: number;
}

export interface SecretStatusItem {
  key: string;
  label: string;
  description: string;
  required: boolean;
  configured: boolean;
  source: "environment" | "persisted" | "auto_generated" | "unset" | string;
}

export interface SystemSecretsResponse {
  secrets: SecretStatusItem[];
  runtime_mode: "kubernetes" | "docker" | string;
  k8s_connected: boolean;
  k8s_namespace?: string;
  k8s_secret_present: boolean;
  configured_by_admin: boolean;
  microsoft_client_id?: string;
  microsoft_tenant_id?: string;
}

export interface UpdateSystemSecretsRequest {
  jwt_secret?: string;
  encryption_key?: string;
  admin_recovery_key?: string;
  db_username?: string;
  db_password?: string;
  microsoft_client_id?: string;
  microsoft_tenant_id?: string;
  restart_deployments?: boolean;
}

export interface NetworkConfigResponse {
  ingress_enabled: boolean;
  domains: string[];
  ingress_class_name?: string;
  standard_https_port: boolean;
  tls_mode: "auto_self_signed" | "custom" | string;
  cert_issuer?: string;
  cert_pem?: string;
  cert_fingerprint?: string;
  cert_expires_at?: string;
  cert_sans?: string[];
  timezone?: string;
  totp_clock_offset_seconds?: number;
  server_unix?: number;
  runtime_mode: "kubernetes" | "docker" | string;
  k8s_connected: boolean;
  k8s_namespace?: string;
  last_applied_at?: string;
  last_apply_status?: string;
  last_apply_message?: string;
  updated_by?: string;
  updated_at?: string;
}

export interface UpdateTimeConfigRequest {
  timezone?: string;
  totp_clock_offset_seconds?: number;
  client_unix_ms?: number;
}

export interface UpdateNetworkConfigRequest {
  ingress_enabled: boolean;
  domains: string[];
  ingress_class_name?: string;
  standard_https_port?: boolean;
  tls_mode?: "auto_self_signed" | "custom" | string;
  cert_issuer?: string;
  custom_cert_pem?: string;
  custom_key_pem?: string;
  restart_deployments?: boolean;
}

export interface MicrosoftDeviceCodeRequest {
  tenant_id?: string;
  client_id?: string;
}

export interface MicrosoftDeviceCodeResponse {
  device_code: string;
  user_code: string;
  verification_uri: string;
  expires_in: number;
  interval: number;
  message: string;
}

export interface MicrosoftPollRequest {
  device_code: string;
  tenant_id?: string;
  client_id?: string;
}

export interface MicrosoftPollResponse {
  status: "pending_authorization" | "slow_down" | "authenticated" | "pending" | "rejected" | "inactive" | "error" | string;
  token?: string;
  user?: User;
  interval?: number;
  error?: string;
}

export interface PortSummary {
  ip?: string;
  private_port: number;
  public_port?: number;
  type: string;
}

export interface DockerContainer {
  id: string;
  names: string[];
  image: string;
  command: string;
  created: number;
  state: string; // "running", "exited", "created", "paused", "restarting"
  status: string;
  ports: PortSummary[];
}

export interface DockerImage {
  id: string;
  repo_tags: string[];
  size: number;
  created: number;
}

export interface ImageSearchResult {
  name: string;
  description: string;
  star_count: number;
  is_official: boolean;
}

export interface DockerPullProgress {
  current?: number;
  total?: number;
  start?: number;
}

export interface DockerPullMessage {
  status?: string;
  progressDetail?: DockerPullProgress;
  progress?: string;
  id?: string;
  error?: string;
  errorDetail?: { message?: string };
}

export interface DockerServer {
  id: number;
  name: string;
  host_url: string;
  tls_verify: boolean;
  tls_ca_cert?: string;
  tls_cert?: string;
  ssh_user?: string;
  ssh_auth_method?: "key" | "password" | string;
  credential_policy?: "save_securely" | "always_prompt" | string;
  credential_source?: "local" | "plugin" | "vault" | string;
  credential_plugin_id?: string;
  secret_reference?: string;
  secret_version?: string;
  vault_config?: string;
  sudo_policy?: "save_securely" | "always_prompt" | string;
  has_saved_sudo_password?: boolean;
  package_manager?: string;
  packages_last_checked?: string;
  available_updates_count?: number;
  security_updates_count?: number;
  is_default: boolean;
  /** True when the server belongs to another user and was shared with the current user. */
  shared?: boolean;
  status: "CONNECTED" | "UNREACHABLE" | "CONNECTING" | "UNKNOWN" | string;
  err_msg?: string;
  containers_count: number;
  images_count: number;
  version?: string;
  created_at: string;
  updated_at: string;
}

export interface CreateServerPayload {
  name: string;
  host_url: string;
  server_host?: string;
  server_port?: string;
  tls_verify?: boolean;
  tls_ca_cert?: string;
  tls_cert?: string;
  tls_key?: string;
  ssh_user?: string;
  ssh_auth_method?: "key" | "password" | string;
  ssh_password?: string;
  ssh_private_key?: string;
  ssh_key_passphrase?: string;
  credential_policy?: "save_securely" | "always_prompt" | string;
  credential_source?: "local" | "plugin" | "vault" | string;
  credential_plugin_id?: string;
  secret_reference?: string;
  secret_version?: string;
  vault_config?: string;
  sudo_policy?: "save_securely" | "always_prompt" | string;
  sudo_password?: string;
  package_manager?: string;
  is_default?: boolean;
}

export interface TestServerPayload {
  host_url?: string;
  server_host?: string;
  server_port?: string;
  tls_verify?: boolean;
  tls_ca_cert?: string;
  tls_cert?: string;
  tls_key?: string;
  ssh_user?: string;
  ssh_auth_method?: "key" | "password" | string;
  ssh_password?: string;
  ssh_private_key?: string;
  ssh_key_passphrase?: string;
  sudo_password?: string;
  credential_source?: "local" | "plugin" | "vault" | string;
  credential_plugin_id?: string;
  secret_reference?: string;
  secret_version?: string;
  vault_config?: string;
}

export interface ServerDiagnosticLog {
  level: "info" | "success" | "warning" | "error";
  message: string;
  timestamp: string;
  suggestion?: string;
  extra?: Record<string, any>;
}

export interface TestServerResult {
  status: "CONNECTED" | "UNREACHABLE";
  version?: string;
  api_version?: string;
  os_arch?: string;
  message?: string;
  error?: string;
  logs?: ServerDiagnosticLog[];
}

export interface K8sPod {
  name: string;
  namespace: string;
  status: string; // "Running", "Pending", "Failed", "Succeeded", "CrashLoopBackOff"
  restarts: number;
  age: string;
  node: string;
  ip: string;
  containers: string[];
}

export interface K8sDeployment {
  name: string;
  namespace: string;
  ready_replicas: number;
  desired_replicas: number;
  available_replicas: number;
  age: string;
  images: string[];
}

export interface AuditLog {
  id: number;
  user_id: number;
  username: string;
  action: string;
  resource_type: string;
  resource_id: string;
  details: string;
  status: "SUCCESS" | "FAILED" | string;
  created_at: string;
}

export interface SystemStatus {
  version: string;
  uptime: string;
  docker_connected: boolean;
  docker_version?: string;
  docker_containers: number;
  docker_images: number;
  k8s_connected: boolean;
  k8s_version?: string;
  k8s_pods: number;
  k8s_deployments: number;
  database_type: string;
  database_status: string;
}

// Docker Compose Stack Types
export interface ComposeService {
  name: string;
  image: string;
  replicas: number;
  running_replicas: number;
  containers: DockerContainer[];
}

export interface ComposeStack {
  name: string;
  status: "running" | "stopped" | "partially_running" | string;
  services: ComposeService[];
  total_containers: number;
  running_containers: number;
  config_files?: string;
  working_dir?: string;
  created: number;
}

export interface DeployStackRequest {
  name: string;
  compose_yaml: string;
  force_recreate?: boolean;
}

export interface ComposeStackYAMLResponse {
  name: string;
  compose_yaml: string;
  source: "database" | "host_file" | "source_file" | "reconstructed" | string;
  config_file?: string;
  working_dir?: string;
  file_path?: string;
  is_read_only?: boolean;
  match_score?: number;
}

export interface UpdateStackYAMLRequest {
  compose_yaml: string;
  redeploy: boolean;
  force_recreate?: boolean;
}

export interface ImageDockerfileResponse {
  image_id: string;
  repo_tags: string[];
  dockerfile: string;
  extend_dockerfile: string;
  source: "database" | "host_file" | "source_file" | "reconstructed" | string;
  context_dir?: string;
  file_path?: string;
  is_read_only?: boolean;
  match_score?: number;
  env?: string[];
  working_dir?: string;
  exposed_ports?: string[];
  entrypoint?: string[];
  cmd?: string[];
}

export interface SourceSearchDir {
  id: number;
  server_id: number;
  path: string;
  recursive: boolean;
  max_depth: number;
  enabled: boolean;
  schedule_enabled: boolean;
  schedule_cron: string;
  last_scanned_at?: string;
  last_scan_error?: string;
  created_at: string;
  updated_at: string;
}

export interface CreateSourceDirRequest {
  path: string;
  recursive?: boolean;
  max_depth?: number;
  enabled?: boolean;
  schedule_enabled?: boolean;
  schedule_cron?: string;
}

export interface UpdateSourceDirRequest {
  path?: string;
  recursive?: boolean;
  max_depth?: number;
  enabled?: boolean;
  schedule_enabled?: boolean;
  schedule_cron?: string;
}

export interface SourceLink {
  id: number;
  server_id: number;
  kind: "image" | "stack";
  target_ref: string;
  file_path: string;
  file_mtime: number;
  content_hash: string;
  match_score: number;
  status: "auto_matched" | "candidate" | "user_confirmed" | "user_rejected" | "unbound" | "stale" | string;
  metadata?: string;
  created_at: string;
  updated_at: string;
}

export interface CandidateWorkloadRecommendation {
  target_ref: string;
  kind: string;
  name: string;
  score: number;
}

export interface BindSourceRequest {
  link_id?: number;
  file_path?: string;
  kind: "image" | "stack";
  target_ref: string;
}

export interface UnbindSourceRequest {
  link_id?: number;
  file_path?: string;
}

export interface SourceScanProgress {
  stage: "discovering" | "reading" | "matching" | "completed" | "error";
  message: string;
  files_found: number;
  matches_made: number;
  current_path?: string;
  error?: string;
}

export interface ImageUpdateInfo {
  image_id: string;
  repo_tags: string[];
  repository: string;
  current_tag: string;
  current_digest?: string;
  retain_tag?: string;
  retain_digest?: string;
  retain_has_update: boolean;
  full_tag?: string;
  full_digest?: string;
  full_has_update: boolean;
  is_rebuild_digest: boolean;
  current_created_at?: string;
  upstream_created_at?: string;
}

export interface UpdateImageRequest {
  server_id: number;
  image_id: string;
  target_tag: string;
  mode: "retain" | "full";
  recreate_containers: boolean;
  remove_old_image: boolean;
}

export interface UpdateImageResult {
  target_tag: string;
  old_image_id: string;
  new_image_id: string;
  recreated_containers: string[];
  rolled_back: boolean;
  error_message?: string;
}

export interface BuildImageRequest {
  tag: string;
  dockerfile: string;
  no_cache?: boolean;
  pull_parent?: boolean;
  build_args?: Record<string, string>;
  context_dir?: string;
}

export interface DockerBuildMessage {
  stream?: string;
  status?: string;
  progress?: string;
  error?: string;
  errorDetail?: { message?: string };
  aux?: { ID?: string };
}

// Host Package Management Types
export interface PackageUpdate {
  name: string;
  current_version: string;
  new_version: string;
  repository?: string;
  is_security: boolean;
  description?: string;
}

export interface HostPackageStatus {
  server_id: number;
  server_name?: string;
  package_manager: string;
  last_checked?: string;
  available_updates_count?: number;
  security_updates_count?: number;
  updates_count?: number;
  security_count?: number;
  requires_sudo?: boolean;
  sudo_policy?: string;
  has_saved_sudo_password?: boolean;
  updates?: PackageUpdate[] | null;
}

export interface CheckPackagesRequest {
  sudo_password?: string;
  package_manager?: string;
}

export interface UpgradePackagesRequest {
  packages?: string[];
  sudo_password?: string;
  package_manager?: string;
}

export interface UpdateSudoPolicyRequest {
  sudo_policy: "save_securely" | "always_prompt" | "";
  sudo_password?: string;
}

export interface UpdatePackageManagerRequest {
  package_manager: string;
}

export interface PackageUpgradeLog {
  type?: "log";
  message: string;
  level: "info" | "stdout" | "stderr" | "error";
  timestamp: string;
}

export interface PackageUpgradeResult {
  success: boolean;
  message: string;
  output?: string;
  remaining_updates_count?: number;
  security_updates_count?: number;
  error?: string;
  code?: string;
}

export interface ActiveUpgradeJob {
  has_active_job: boolean;
  job_id?: string;
  server_id?: number;
  server_name?: string;
  status?: "running" | "success" | "failed";
  package_manager?: string;
  packages?: string[];
  started_at?: string;
  finished_at?: string;
  duration_seconds?: number;
  logs_count?: number;
  logs?: PackageUpgradeLog[];
  result?: PackageUpgradeResult;
}



export interface ProvisionKeyPayload {
  server_host: string;
  server_port?: string;
  ssh_user: string;
  ssh_password: string;
  sudo_password?: string;
  private_key?: string;
}

export interface ProvisionStep {
  name: string;
  status: "ok" | "skipped" | "failed" | "sudo_required";
  message?: string;
}

export interface ProvisionKeyResult {
  success: boolean;
  code?: string;
  message: string;
  steps: ProvisionStep[];
  private_key?: string;
  public_key?: string;
  host_key_fingerprint?: string;
  sudo_required?: boolean;
}

// --- Plugin System Types ---

export interface PluginRuntimeConfig {
  type: "none" | "wasm" | "container";
  entrypoint?: string;
  dockerfile?: string;
  port?: number;
}

export interface PluginFrontendConfig {
  entrypoint?: string;
}

export interface PluginSidebarExtension {
  id: string;
  title: string;
  icon?: string;
  badge?: string;
}

export interface PluginDashboardExtension {
  id: string;
  title: string;
}

export interface PluginServerTabExtension {
  id: string;
  title: string;
}

export interface PluginUIExtensions {
  sidebar?: PluginSidebarExtension[];
  dashboard_widgets?: PluginDashboardExtension[];
  server_tabs?: PluginServerTabExtension[];
}

export interface PluginManifest {
  id: string;
  name: string;
  version: string;
  description: string;
  author: string;
  homepage?: string;
  license?: string;
  min_kraken_version?: string;
  runtime?: PluginRuntimeConfig;
  frontend?: PluginFrontendConfig;
  permissions?: string[];
  allowed_hosts?: string[];
  ui_extensions?: PluginUIExtensions;
}

export interface InstalledPlugin {
  id: number;
  plugin_id: string;
  name: string;
  version: string;
  description: string;
  author: string;
  homepage?: string;
  license?: string;
  runtime_type: "none" | "wasm" | "container";
  status: "installed" | "enabled" | "disabled" | "error";
  enabled_for_all?: boolean;
  last_error?: string;
  manifest_json: string;
  granted_permissions?: string;
  sha256?: string;
  signature_verified: boolean;
  signer_key_id?: string;
  source_url?: string;
  install_path: string;
  container_id?: string;
  installed_by?: string;
  icon_url?: string;
  created_at: string;
  updated_at: string;
}

export interface PluginInspectResponse {
  manifest: PluginManifest;
  sha256: string;
  has_signature: boolean;
  signature_verified: boolean;
  signer_key_id?: string;
  signer_name?: string;
  archive_format: "zip" | "tar.gz" | "directory" | string;
  size_bytes: number;
  readme_markdown?: string;
  icon_svg?: string;
  icon_url?: string;
  needs_compilation?: boolean;
  source_detected?: boolean;
  source_files?: string[];
}

export interface PluginCatalogItem {
  id: string;
  name: string;
  version: string;
  description: string;
  author: string;
  homepage?: string;
  license?: string;
  download_url: string;
  sha256: string;
  icon_url?: string;
  icon_svg?: string;
  readme_markdown?: string;
  runtime_type: "none" | "wasm" | "container";
  permissions: string[];
  ui_extensions?: PluginUIExtensions;
  is_installed?: boolean;
  installed_version?: string;
  has_update?: boolean;
}

export interface PluginCatalogSource {
  id: number;
  name: string;
  url: string;
  enabled: boolean;
  last_synced_at?: string;
  created_at: string;
  updated_at: string;
}

export interface PluginTrustedKey {
  id: number;
  name: string;
  public_key_ed25519: string;
  fingerprint: string;
  added_by?: string;
  created_at: string;
}

export interface PluginCallResponse<T = any> {
  success: boolean;
  result?: T;
  error?: string;
}

// Key Vault & Dynamic Credential Resolution types
export interface VaultSecretItem {
  id: string;
  name: string;
  version?: string;
  content_type?: string;
  vault_uri?: string;
  enabled: boolean;
  created_at?: string;
  updated_at?: string;
  expires_at?: string;
  tags?: Record<string, string>;
}

export interface ListVaultSecretsRequest {
  vault_config?: Record<string, any>;
  filter?: string;
  content_type?: string;
}

export interface ListVaultSecretsResponse {
  secrets: VaultSecretItem[];
}

export interface PutVaultSecretRequest {
  name: string;
  value: string;
  content_type?: "ssh-private-key" | "password" | string;
  vault_config?: Record<string, any>;
  tags?: Record<string, string>;
}

export interface TestVaultConnectionRequest {
  vault_config?: Record<string, any>;
}

export interface TestVaultConnectionResponse {
  success: boolean;
  message: string;
  vault?: string;
  user?: string;
}

// Native Encrypted Plugin Secrets (AES-256-GCM, scoped per plugin & user)
export interface PluginSecretMetadata {
  name: string;
  content_type?: string;
  description?: string;
  created_at: string;
  updated_at: string;
}

export interface PutPluginSecretRequest {
  name: string;
  value: string;
  content_type?: string;
  description?: string;
}

export interface ListPluginSecretsResponse {
  secrets: PluginSecretMetadata[];
}

export interface ResolvedCredentials {
  ssh_user?: string;
  ssh_auth_method?: "key" | "password";
  ssh_password?: string;
  ssh_private_key?: string;
  ssh_key_passphrase?: string;
  tls_key?: string;
  tls_cert?: string;
  tls_ca_cert?: string;
  sudo_password?: string;
}


export interface K8sEventSummary {
  type: string;
  reason: string;
  object: string;
  message: string;
  count: number;
  last_seen: string;
}

export interface K8sResourceDescription {
  kind: string;
  namespace: string;
  name: string;
  source: "api" | "kubectl" | "docker" | string;
  manifest: string;
  describe?: string;
  events: K8sEventSummary[] | null;
}

export interface ServerAccess {
  server_id: number;
  owner_id: number;
  user_ids: number[];
}

export type HostCronjobSource = "user_crontab" | "system_crontab" | "cron_d" | "systemd_timer";

export interface HostCronjob {
  id: string;
  source: HostCronjobSource | string;
  source_file: string;
  user: string;
  schedule: string;
  command: string;
  raw_line?: string;
  description?: string;
  next_run?: string;
  last_run?: string;
  enabled: boolean;
  is_critical?: boolean;
  critical_reason?: string;
}

export interface CreateHostCronjobPayload {
  source: "user_crontab" | "system_crontab" | "cron_d";
  cron_d_file?: string;
  user?: string;
  schedule: string;
  command: string;
  sudo_password?: string;
}

export interface DeleteHostCronjobPayload {
  source: "user_crontab" | "system_crontab" | "cron_d";
  source_file: string;
  user?: string;
  raw_line: string;
  sudo_password?: string;
}

export interface UpdateHostCronjobPayload {
  source: "user_crontab" | "system_crontab" | "cron_d";
  source_file: string;
  user?: string;
  old_raw_line: string;
  schedule: string;
  command: string;
  sudo_password?: string;
}

export interface HostCronjobsResponse {
  server_id: number;
  server_name: string;
  cronjobs: HostCronjob[];
  sources: string[];
  warnings?: string[];
  collected_at: string;
}

export interface HostProcess {
  pid: number;
  ppid: number;
  user: string;
  state: string;
  state_raw: string;
  cpu_percent: number;
  mem_percent: number;
  rss_kb: number;
  vsz_kb: number;
  elapsed: string;
  name: string;
  command: string;
}

export interface HostSystemSummary {
  cpu_cores: number;
  load_avg_1: number;
  load_avg_5: number;
  load_avg_15: number;
  mem_total_kb: number;
  mem_used_kb: number;
  mem_available_kb: number;
  mem_percent: number;
  swap_total_kb: number;
  swap_used_kb: number;
  uptime_seconds: number;
  total_processes: number;
  running_processes: number;
  sleeping_processes: number;
  zombie_processes: number;
}

export interface HostProcessesResponse {
  server_id: number;
  server_name: string;
  summary: HostSystemSummary;
  processes: HostProcess[];
  warnings?: string[];
  collected_at: string;
}

export interface HostProcessDetailsResponse {
  server_id: number;
  server_name: string;
  pid: number;
  exe?: string;
  cwd?: string;
  cmdline?: string;
  systemd_unit?: string;
  threads: number;
  open_fds_count: number;
  stdout_target?: string;
  stderr_target?: string;
  status_raw?: string;
  io_raw?: string;
  sockets?: string[];
  open_files?: string[];
  journal_logs?: string;
  stdout_tail?: string;
  stderr_tail?: string;
  collected_at: string;
}

export type ProcessSignal = "SIGTERM" | "SIGKILL" | "SIGHUP" | "SIGINT" | "SIGSTOP" | "SIGCONT";

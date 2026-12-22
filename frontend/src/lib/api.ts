import {
  DockerPullMessage,
  K8sResourceDescription,
  ServerAccess,
  ServerDiagnosticLog,
  TestServerPayload,
  TestServerResult,
  ComposeStack,
  DeployStackRequest,
  ComposeStackYAMLResponse,
  UpdateStackYAMLRequest,
  ImageDockerfileResponse,
  BuildImageRequest,
  DockerBuildMessage,
  HostPackageStatus,
  HostCronjobsResponse,
  CreateHostCronjobPayload,
  UpdateHostCronjobPayload,
  DeleteHostCronjobPayload,
  HostProcessesResponse,
  HostProcessDetailsResponse,
  ProcessSignal,
  PackageUpgradeLog,
  PackageUpgradeResult,
  ActiveUpgradeJob,
  OTPSetupResponse,
  RecoverPasswordOTPPayload,
  ProvisionKeyPayload,
  ProvisionKeyResult,
  SourceSearchDir,
  CreateSourceDirRequest,
  UpdateSourceDirRequest,
  SourceLink,
  SourceScanProgress,
  ImageUpdateInfo,
  UpdateImageRequest,
  UpdateImageResult,
  BindSourceRequest,
  UnbindSourceRequest,
  InstalledPlugin,
  PluginUIExtensions,
  PluginInspectResponse,
  PluginCatalogItem,
  PluginCatalogSource,
  PluginTrustedKey,
  PluginCallResponse,
  ListVaultSecretsRequest,
  ListVaultSecretsResponse,
  PutVaultSecretRequest,
  VaultSecretItem,
  TestVaultConnectionRequest,
  TestVaultConnectionResponse,
  PluginSecretMetadata,
  PutPluginSecretRequest,
  ListPluginSecretsResponse,
  AuthResponse,
  SetupStatusResponse,
  InitialSetupRequest,
  NetworkConfigResponse,
  UpdateNetworkConfigRequest,
  UpdateTimeConfigRequest,
  SystemSecretsResponse,
  UpdateSystemSecretsRequest,
} from "@/types";

const TOKEN_KEY = process.env.NEXT_PUBLIC_AUTH_TOKEN_STORAGE_KEY || "kraken_auth_token";
const ACTIVE_SERVER_KEY = process.env.NEXT_PUBLIC_ACTIVE_SERVER_STORAGE_KEY || "kraken_active_server_id";

export class ApiError extends Error {
  status: number;
  data: unknown;

  constructor(message: string, status: number, data?: unknown) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.data = data;
  }
}

export function getToken(): string | null {
  if (typeof window === "undefined") return null;
  return localStorage.getItem(TOKEN_KEY);
}

export function setToken(token: string): void {
  if (typeof window === "undefined") return;
  localStorage.setItem(TOKEN_KEY, token);
}

export function removeToken(): void {
  if (typeof window === "undefined") return;
  localStorage.removeItem(TOKEN_KEY);
}

export function getActiveServerId(): number | null {
  if (typeof window === "undefined") return null;
  const raw = localStorage.getItem(ACTIVE_SERVER_KEY);
  if (!raw) return null;
  const id = parseInt(raw, 10);
  return isNaN(id) ? null : id;
}

export function setActiveServerId(id: number | null): void {
  if (typeof window === "undefined") return;
  if (id === null) {
    localStorage.removeItem(ACTIVE_SERVER_KEY);
  } else {
    localStorage.setItem(ACTIVE_SERVER_KEY, id.toString());
  }
}

export function getBaseApiUrl(): string {
  if (typeof window !== "undefined") {
    const protocol = window.location.protocol;
    const hostname = window.location.hostname;

    // When accessed via HTTPS (e.g. reverse proxy terminating TLS), all API
    // requests must be same-origin (relative path) to avoid mixed-content and cert warnings.
    if (protocol === "https:") {
      return "";
    }

    if (process.env.NEXT_PUBLIC_API_URL) {
      const configured = process.env.NEXT_PUBLIC_API_URL.replace(/\/$/, "");
      try {
        const parsed = new URL(configured);
        // If accessed via LAN IP / remote host but configured API URL was hardcoded to localhost/127.0.0.1,
        // dynamically route requests to the same host IP on the backend port.
        if (parsed.hostname === "localhost" || parsed.hostname === "127.0.0.1") {
          if (hostname !== "localhost" && hostname !== "127.0.0.1") {
            const port = parsed.port || "8080";
            return `${protocol}//${hostname}:${port}`;
          }
        }
        return configured;
      } catch {
        // ignore and fallback
      }
    }
    return "";
  }
  return process.env.INTERNAL_API_URL || process.env.NEXT_PUBLIC_API_URL || "http://backend:8080";
}

// Expired/invalid sessions (including a lost Microsoft broker session) answer 401; send the user back to login
function handleUnauthorized(status: number, endpoint: string): void {
  if (status !== 401) return;
  // Do not treat host-level operations (like sudo password prompts) as JWT authentication logout
  if (endpoint.startsWith("/api/hosts/")) return;
  if (
    typeof window !== "undefined" &&
    !window.location.pathname.startsWith("/login") &&
    !window.location.pathname.startsWith("/setup")
  ) {
    removeToken();
    window.location.href = "/login";
  }
}

async function request<T>(
  endpoint: string,
  options: RequestInit = {}
): Promise<T> {
  const token = getToken();
  const activeServerId = getActiveServerId();
  const headers = new Headers(options.headers || {});

  if (!headers.has("Content-Type") && !(options.body instanceof FormData)) {
    headers.set("Content-Type", "application/json");
  }

  if (token) {
    headers.set("Authorization", `Bearer ${token}`);
  }

  if (activeServerId && !headers.has("X-Server-ID")) {
    headers.set("X-Server-ID", activeServerId.toString());
  }

  // Ensure leading slash
  const cleanEndpoint = endpoint.startsWith("/") ? endpoint : `/${endpoint}`;
  const baseUrl = getBaseApiUrl();
  const url = `${baseUrl}${cleanEndpoint}`;

  const config: RequestInit = {
    ...options,
    headers,
  };

  try {
    const response = await fetch(url, config);

    handleUnauthorized(response.status, cleanEndpoint);

    let responseData: any = null;
    const contentType = response.headers.get("content-type");
    if (contentType && contentType.includes("application/json")) {
      responseData = await response.json().catch(() => null);
    } else {
      responseData = await response.text().catch(() => null);
    }

    if (!response.ok) {
      const errorMessage =
        (typeof responseData === "object" && responseData?.error) ||
        (typeof responseData === "object" && responseData?.message) ||
        (typeof responseData === "string" && responseData) ||
        `Request failed with status ${response.status}: ${response.statusText}`;

      throw new ApiError(errorMessage, response.status, responseData);
    }

    // Backend list endpoints respond with a `{ "data": ... }` envelope; unwrap it
    // when it's the only key so callers receive the payload directly.
    if (
      responseData &&
      typeof responseData === "object" &&
      !Array.isArray(responseData) &&
      Object.keys(responseData).length === 1 &&
      "data" in responseData
    ) {
      return responseData.data as T;
    }

    return responseData as T;
  } catch (error) {
    if (error instanceof ApiError) {
      throw error;
    }
    throw new ApiError(
      error instanceof Error ? error.message : "Network error or connection refused",
      0
    );
  }
}

export const api = {
  get: <T>(url: string, options?: RequestInit) =>
    request<T>(url, { ...options, method: "GET" }),

  post: <T>(url: string, data?: unknown, options?: RequestInit) =>
    request<T>(url, {
      ...options,
      method: "POST",
      body: data !== undefined ? JSON.stringify(data) : undefined,
    }),

  put: <T>(url: string, data?: unknown, options?: RequestInit) =>
    request<T>(url, {
      ...options,
      method: "PUT",
      body: data !== undefined ? JSON.stringify(data) : undefined,
    }),

  delete: <T>(url: string, options?: RequestInit) =>
    request<T>(url, { ...options, method: "DELETE" }),
};

export async function pullImageStream(
  imageName: string,
  onMessage: (msg: DockerPullMessage) => void,
  signal?: AbortSignal
): Promise<void> {
  const baseUrl = getBaseApiUrl();
  const token = getToken();
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
  };
  if (token) {
    headers["Authorization"] = `Bearer ${token}`;
  }
  const activeServerId = getActiveServerId();
  if (activeServerId) {
    headers["X-Server-ID"] = activeServerId.toString();
  }

  const response = await fetch(`${baseUrl}/api/docker/images/pull/stream`, {
    method: "POST",
    headers,
    body: JSON.stringify({ image: imageName }),
    signal,
  });

  handleUnauthorized(response.status, "/api/docker/images/pull/stream");
  if (!response.ok) {
    let errText = `Failed to pull image (${response.status})`;
    try {
      const errJson = await response.json();
      errText = errJson.error || errJson.message || errText;
    } catch {
      // ignore
    }
    throw new ApiError(errText, response.status);
  }

  const reader = response.body?.getReader();
  if (!reader) {
    throw new ApiError("Streaming unsupported by browser", 0);
  }

  const decoder = new TextDecoder();
  let buffer = "";

  while (true) {
    const { done, value } = await reader.read();
    if (done) break;

    buffer += decoder.decode(value, { stream: true });
    const lines = buffer.split("\n");
    buffer = lines.pop() || "";

    for (const line of lines) {
      const trimmed = line.trim();
      if (!trimmed) continue;
      try {
        const parsed = JSON.parse(trimmed) as DockerPullMessage;
        onMessage(parsed);
        if (parsed.error) {
          throw new ApiError(parsed.error, 500, parsed);
        }
      } catch (e) {
        if (e instanceof ApiError) throw e;
      }
    }
  }

  if (buffer.trim()) {
    try {
      const parsed = JSON.parse(buffer.trim()) as DockerPullMessage;
      onMessage(parsed);
      if (parsed.error) {
        throw new ApiError(parsed.error, 500, parsed);
      }
    } catch (e) {
      if (e instanceof ApiError) throw e;
    }
  }
}

export async function testServerStream(
  payload: TestServerPayload,
  onLog: (log: ServerDiagnosticLog) => void,
  signal?: AbortSignal
): Promise<TestServerResult> {
  const baseUrl = getBaseApiUrl();
  const token = getToken();
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
  };
  if (token) {
    headers["Authorization"] = `Bearer ${token}`;
  }

  const response = await fetch(`${baseUrl}/api/docker/servers/test/stream`, {
    method: "POST",
    headers,
    body: JSON.stringify(payload),
    signal,
  });

  handleUnauthorized(response.status, "/api/docker/servers/test/stream");
  if (!response.ok) {
    let errText = `Failed to test server connection (${response.status})`;
    try {
      const errJson = await response.json();
      errText = errJson.error || errJson.message || errText;
    } catch {
      // ignore
    }
    throw new ApiError(errText, response.status);
  }

  const reader = response.body?.getReader();
  if (!reader) {
    throw new ApiError("Streaming unsupported by browser", 0);
  }

  const decoder = new TextDecoder();
  let buffer = "";
  let finalResult: TestServerResult = {
    status: "UNREACHABLE",
    message: "No response received",
  };

  const processLine = (rawLine: string) => {
    const trimmed = rawLine.trim();
    if (!trimmed) return;
    try {
      const parsed = JSON.parse(trimmed);
      if (parsed.type === "result") {
        finalResult = {
          status: parsed.status || "UNREACHABLE",
          version: parsed.version,
          message: parsed.message,
          error: parsed.error,
        };
      } else if (parsed.level && parsed.message) {
        onLog(parsed as ServerDiagnosticLog);
      }
    } catch {
      // ignore
    }
  };

  while (true) {
    const { done, value } = await reader.read();
    if (done) break;

    buffer += decoder.decode(value, { stream: true });
    const lines = buffer.split("\n");
    buffer = lines.pop() || "";

    for (const line of lines) {
      processLine(line);
    }
  }

  if (buffer.trim()) {
    processLine(buffer.trim());
  }

  return finalResult;
}

export async function getWsTicket(): Promise<string | null> {
  try {
    const res = await request<{ ticket: string }>("/api/auth/ws-ticket", {
      method: "POST",
    });
    return res.ticket || null;
  } catch {
    return null;
  }
}

// Docker Compose Stacks
export async function getComposeStacks(serverId?: number): Promise<ComposeStack[]> {
  const headers: Record<string, string> = {};
  if (serverId) headers["X-Server-ID"] = serverId.toString();
  return api.get<ComposeStack[]>("/api/docker/stacks", { headers });
}

export async function getComposeStack(name: string, serverId?: number): Promise<ComposeStack> {
  const headers: Record<string, string> = {};
  if (serverId) headers["X-Server-ID"] = serverId.toString();
  return api.get<ComposeStack>(`/api/docker/stacks/${name}`, { headers });
}

export async function startComposeStack(name: string, serverId?: number): Promise<{ message: string }> {
  const headers: Record<string, string> = {};
  if (serverId) headers["X-Server-ID"] = serverId.toString();
  return api.post<{ message: string }>(`/api/docker/stacks/${name}/start`, {}, { headers });
}

export async function stopComposeStack(name: string, serverId?: number): Promise<{ message: string }> {
  const headers: Record<string, string> = {};
  if (serverId) headers["X-Server-ID"] = serverId.toString();
  return api.post<{ message: string }>(`/api/docker/stacks/${name}/stop`, {}, { headers });
}

export async function restartComposeStack(name: string, serverId?: number): Promise<{ message: string }> {
  const headers: Record<string, string> = {};
  if (serverId) headers["X-Server-ID"] = serverId.toString();
  return api.post<{ message: string }>(`/api/docker/stacks/${name}/restart`, {}, { headers });
}

export async function restartComposeService(name: string, service: string, serverId?: number): Promise<{ message: string }> {
  const headers: Record<string, string> = {};
  if (serverId) headers["X-Server-ID"] = serverId.toString();
  return api.post<{ message: string }>(
    `/api/docker/stacks/${name}/services/${encodeURIComponent(service)}/restart`,
    {},
    { headers }
  );
}

export async function redeployComposeStack(
  name: string,
  options: { build: boolean; down: boolean },
  serverId?: number
): Promise<{ message: string; output?: string }> {
  const headers: Record<string, string> = {};
  if (serverId) headers["X-Server-ID"] = serverId.toString();
  return api.post<{ message: string; output?: string }>(`/api/docker/stacks/${name}/redeploy`, options, { headers });
}

export async function restartContainer(id: string, serverId?: number): Promise<{ message: string }> {
  const headers: Record<string, string> = {};
  if (serverId) headers["X-Server-ID"] = serverId.toString();
  return api.post<{ message: string }>(`/api/docker/containers/${encodeURIComponent(id)}/restart`, {}, { headers });
}

export async function removeComposeStack(name: string, serverId?: number, removeVolumes: boolean = false): Promise<{ message: string }> {
  const headers: Record<string, string> = {};
  if (serverId) headers["X-Server-ID"] = serverId.toString();
  return api.delete<{ message: string }>(`/api/docker/stacks/${name}?volumes=${removeVolumes}`, { headers });
}

export async function deployComposeStack(payload: DeployStackRequest, serverId?: number): Promise<{ message: string }> {
  const headers: Record<string, string> = {};
  if (serverId) headers["X-Server-ID"] = serverId.toString();
  return api.post<{ message: string }>("/api/docker/stacks/deploy", payload, { headers });
}

export async function getComposeStackYAML(name: string, serverId?: number): Promise<ComposeStackYAMLResponse> {
  const headers: Record<string, string> = {};
  if (serverId) headers["X-Server-ID"] = serverId.toString();
  return api.get<ComposeStackYAMLResponse>(`/api/docker/stacks/${name}/yaml`, { headers });
}

export async function updateComposeStackYAML(
  name: string,
  payload: UpdateStackYAMLRequest,
  serverId?: number
): Promise<{ message: string }> {
  const headers: Record<string, string> = {};
  if (serverId) headers["X-Server-ID"] = serverId.toString();
  return api.put<{ message: string }>(`/api/docker/stacks/${name}/yaml`, payload, { headers });
}

// Docker Image Dockerfile & Build
export async function getImageDockerfile(idOrTag: string, serverId?: number): Promise<ImageDockerfileResponse> {
  const headers: Record<string, string> = {};
  if (serverId) headers["X-Server-ID"] = serverId.toString();
  return api.get<ImageDockerfileResponse>(`/api/docker/images/dockerfile?id=${encodeURIComponent(idOrTag)}`, { headers });
}

export async function saveImageDockerfile(
  payload: { tag: string; image_id?: string; dockerfile: string },
  serverId?: number
): Promise<{ message: string }> {
  const headers: Record<string, string> = {};
  if (serverId) headers["X-Server-ID"] = serverId.toString();
  return api.put<{ message: string }>("/api/docker/images/dockerfile", payload, { headers });
}

export async function buildImageStream(
  payload: BuildImageRequest,
  onMessage: (msg: DockerBuildMessage) => void,
  signal?: AbortSignal,
  serverId?: number
): Promise<void> {
  const baseUrl = getBaseApiUrl();
  const token = getToken();
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
  };
  if (token) {
    headers["Authorization"] = `Bearer ${token}`;
  }
  const activeServerId = serverId || getActiveServerId();
  if (activeServerId) {
    headers["X-Server-ID"] = activeServerId.toString();
  }

  const response = await fetch(`${baseUrl}/api/docker/images/build/stream`, {
    method: "POST",
    headers,
    body: JSON.stringify(payload),
    signal,
  });

  handleUnauthorized(response.status, "/api/docker/images/build/stream");
  if (!response.ok) {
    let errText = `Failed to build image (${response.status})`;
    try {
      const errJson = await response.json();
      errText = errJson.error || errJson.message || errText;
    } catch {
      // ignore
    }
    throw new ApiError(errText, response.status);
  }

  const reader = response.body?.getReader();
  if (!reader) {
    throw new ApiError("Streaming unsupported by browser", 0);
  }

  const decoder = new TextDecoder();
  let buffer = "";

  while (true) {
    const { done, value } = await reader.read();
    if (done) break;

    buffer += decoder.decode(value, { stream: true });
    const lines = buffer.split("\n");
    buffer = lines.pop() || "";

    for (const line of lines) {
      const trimmed = line.trim();
      if (!trimmed) continue;
      try {
        const parsed = JSON.parse(trimmed) as DockerBuildMessage;
        onMessage(parsed);
        if (parsed.error) {
          throw new ApiError(parsed.error, 500, parsed);
        }
      } catch (e) {
        if (e instanceof ApiError) throw e;
      }
    }
  }

  if (buffer.trim()) {
    try {
      const parsed = JSON.parse(buffer.trim()) as DockerBuildMessage;
      onMessage(parsed);
      if (parsed.error) {
        throw new ApiError(parsed.error, 500, parsed);
      }
    } catch (e) {
      if (e instanceof ApiError) throw e;
    }
  }
}

// Host Packages & Sudo Policy
export async function getHostPackages(serverId: number): Promise<HostPackageStatus> {
  return api.get<HostPackageStatus>(`/api/hosts/${serverId}/packages`);
}

export async function updateHostPackageManager(
  serverId: number,
  packageManager: string
): Promise<{ message: string; package_manager: string }> {
  return api.put<{ message: string; package_manager: string }>(`/api/hosts/${serverId}/package-manager`, {
    package_manager: packageManager,
  });
}

export async function checkHostPackages(
  serverId: number,
  sudoPassword?: string,
  packageManager?: string,
  saveSudoPolicy?: string
): Promise<HostPackageStatus> {
  const headers: Record<string, string> = {};
  if (sudoPassword) headers["X-Sudo-Password"] = sudoPassword;
  return api.post<HostPackageStatus>(
    `/api/hosts/${serverId}/packages/check`,
    { sudo_password: sudoPassword, package_manager: packageManager, save_sudo_policy: saveSudoPolicy },
    { headers }
  );
}

export async function upgradeHostPackages(
  serverId: number,
  packages?: string[],
  sudoPassword?: string,
  packageManager?: string,
  saveSudoPolicy?: string
): Promise<{ message: string }> {
  const headers: Record<string, string> = {};
  if (sudoPassword) headers["X-Sudo-Password"] = sudoPassword;
  return api.post<{ message: string }>(
    `/api/hosts/${serverId}/packages/upgrade`,
    { packages, sudo_password: sudoPassword, package_manager: packageManager, save_sudo_policy: saveSudoPolicy },
    { headers }
  );
}

export async function upgradeHostPackagesStream(
  serverId: number,
  packages?: string[],
  sudoPassword?: string,
  packageManager?: string,
  onLog?: (log: PackageUpgradeLog) => void,
  signal?: AbortSignal,
  saveSudoPolicy?: string,
  method: "GET" | "POST" = "POST"
): Promise<PackageUpgradeResult> {
  const baseUrl = getBaseApiUrl();
  const token = getToken();
  const headers: Record<string, string> = {};
  if (method === "POST") {
    headers["Content-Type"] = "application/json";
  }
  if (token) {
    headers["Authorization"] = `Bearer ${token}`;
  }
  if (sudoPassword) {
    headers["X-Sudo-Password"] = sudoPassword;
  }

  const response = await fetch(`${baseUrl}/api/hosts/${serverId}/packages/upgrade/stream`, {
    method,
    headers,
    body: method === "POST" ? JSON.stringify({
      packages,
      sudo_password: sudoPassword,
      package_manager: packageManager,
      save_sudo_policy: saveSudoPolicy,
    }) : undefined,
    signal,
  });

  if (!response.ok) {
    let errText = `Falha ao iniciar atualização de pacotes (${response.status})`;
    let errData: any = null;
    try {
      errData = await response.json();
      errText = errData.error || errData.message || errText;
    } catch {
      // ignore
    }
    throw new ApiError(errText, response.status, errData);
  }

  const reader = response.body?.getReader();
  if (!reader) {
    throw new ApiError("Streaming não suportado pelo navegador", 0);
  }

  const decoder = new TextDecoder();
  let buffer = "";
  let finalResult: PackageUpgradeResult = {
    success: false,
    message: "Nenhuma resposta final recebida do servidor",
  };

  const processLine = (rawLine: string) => {
    const trimmed = rawLine.trim();
    if (!trimmed) return;
    try {
      const parsed = JSON.parse(trimmed);
      if (parsed.type === "result") {
        finalResult = {
          success: Boolean(parsed.success),
          message: parsed.message || (parsed.success ? "Atualização concluída com sucesso" : "Falha na atualização"),
          output: parsed.output,
          remaining_updates_count: parsed.remaining_updates_count,
          security_updates_count: parsed.security_updates_count,
          error: parsed.error,
          code: parsed.code,
        };
      } else if (parsed.type === "log" || parsed.message) {
        if (onLog) {
          onLog({
            type: "log",
            message: parsed.message,
            level: parsed.level || "stdout",
            timestamp: parsed.timestamp || new Date().toISOString(),
          });
        }
      }
    } catch {
      if (onLog && trimmed) {
        onLog({
          type: "log",
          message: trimmed,
          level: "stdout",
          timestamp: new Date().toISOString(),
        });
      }
    }
  };

  while (true) {
    const { done, value } = await reader.read();
    if (done) break;

    buffer += decoder.decode(value, { stream: true });
    const lines = buffer.split("\n");
    buffer = lines.pop() || "";

    for (const line of lines) {
      processLine(line);
    }
  }

  if (buffer.trim()) {
    processLine(buffer.trim());
  }

  return finalResult;
}

export async function updateHostSudoPolicy(serverId: number, sudoPolicy: string, sudoPassword?: string): Promise<{ message: string }> {
  return api.post<{ message: string }>(`/api/hosts/${serverId}/sudo-policy`, { sudo_policy: sudoPolicy, sudo_password: sudoPassword });
}

export async function clearHostSudoPassword(serverId: number): Promise<{ message: string }> {
  return api.delete<{ message: string }>(`/api/hosts/${serverId}/sudo-password`);
}

export async function getActiveHostUpgradeJob(serverId: number): Promise<ActiveUpgradeJob> {
  return api.get<ActiveUpgradeJob>(`/api/hosts/${serverId}/packages/upgrade/active`);
}

export async function listActiveHostUpgradeJobs(): Promise<Array<{
  server_id: number;
  server_name: string;
  status: string;
  package_manager: string;
  started_at: string;
  logs_count: number;
}>> {
  return api.get(`/api/hosts/packages/upgrade/active`);
}

export async function getOTPSetup(): Promise<OTPSetupResponse> {
  return api.get<OTPSetupResponse>("/api/auth/otp/setup");
}

export async function verifyOTPSetup(code: string): Promise<{ message: string; otp_enabled: boolean }> {
  return api.post<{ message: string; otp_enabled: boolean }>("/api/auth/otp/verify-setup", { code });
}

export async function disableOTP(password: string, code: string): Promise<{ message: string; otp_enabled: boolean }> {
  return api.post<{ message: string; otp_enabled: boolean }>("/api/auth/otp/disable", { password, code });
}

export async function recoverPasswordOTP(payload: RecoverPasswordOTPPayload): Promise<{ message: string }> {
  return api.post<{ message: string }>("/api/auth/recover-password/otp", payload);
}




// Configures key-based SSH access on a remote host using a one-time user/password (never persisted)
export async function provisionHostKey(payload: ProvisionKeyPayload): Promise<ProvisionKeyResult> {
  return api.post<ProvisionKeyResult>("/api/hosts/provision-key", payload);
}

// Source Search Directories & Host File Discovery
export async function listSourceDirs(serverId: number): Promise<SourceSearchDir[]> {
  return api.get<SourceSearchDir[]>(`/api/hosts/${serverId}/source-dirs`);
}

export async function createSourceDir(serverId: number, payload: CreateSourceDirRequest): Promise<SourceSearchDir> {
  return api.post<SourceSearchDir>(`/api/hosts/${serverId}/source-dirs`, payload);
}

export async function updateSourceDir(serverId: number, dirId: number, payload: UpdateSourceDirRequest): Promise<SourceSearchDir> {
  return api.put<SourceSearchDir>(`/api/hosts/${serverId}/source-dirs/${dirId}`, payload);
}

export async function deleteSourceDir(serverId: number, dirId: number): Promise<{ message: string }> {
  return api.delete<{ message: string }>(`/api/hosts/${serverId}/source-dirs/${dirId}`);
}

export async function listSourceLinks(serverId: number, kind?: string, ref?: string): Promise<SourceLink[]> {
  let url = `/api/hosts/${serverId}/sources/links`;
  const params: string[] = [];
  if (kind) params.push(`kind=${encodeURIComponent(kind)}`);
  if (ref) params.push(`ref=${encodeURIComponent(ref)}`);
  if (params.length > 0) url += `?${params.join("&")}`;
  return api.get<SourceLink[]>(url);
}

export async function confirmSourceLink(serverId: number, linkId: number): Promise<{ message: string }> {
  return api.post<{ message: string }>(`/api/hosts/${serverId}/sources/links/${linkId}/confirm`, {});
}

export async function rejectSourceLink(serverId: number, linkId: number): Promise<{ message: string }> {
  return api.post<{ message: string }>(`/api/hosts/${serverId}/sources/links/${linkId}/reject`, {});
}

export async function listDiscoveredFiles(serverId: number, kind?: string): Promise<SourceLink[]> {
  let url = `/api/hosts/${serverId}/sources/files`;
  if (kind) url += `?kind=${encodeURIComponent(kind)}`;
  return api.get<SourceLink[]>(url);
}

export async function getSourceContent(serverId: number, path: string): Promise<{ file_path: string; content: string; is_read_only: boolean }> {
  return api.get<{ file_path: string; content: string; is_read_only: boolean }>(
    `/api/hosts/${serverId}/sources/content?path=${encodeURIComponent(path)}`
  );
}

export async function bindSource(serverId: number, payload: BindSourceRequest): Promise<SourceLink> {
  return api.post<SourceLink>(`/api/hosts/${serverId}/sources/bind`, payload);
}

export async function unbindSource(serverId: number, target: number | UnbindSourceRequest): Promise<{ message: string }> {
  const payload = typeof target === "number" ? { link_id: target } : target;
  return api.post<{ message: string }>(`/api/hosts/${serverId}/sources/unbind`, payload);
}

export async function scanSourcesStream(
  serverId: number,
  onProgress?: (p: SourceScanProgress) => void,
  sudoPassword?: string,
  signal?: AbortSignal
): Promise<{ total_files_found: number; image_matches: number; stack_matches: number }> {
  const baseUrl = getBaseApiUrl();
  const token = getToken();
  const headers: Record<string, string> = {
    Accept: "text/event-stream",
  };
  if (token) headers["Authorization"] = `Bearer ${token}`;
  if (sudoPassword) headers["X-Sudo-Password"] = sudoPassword;

  const res = await fetch(`${baseUrl}/api/hosts/${serverId}/sources/scan`, {
    method: "POST",
    headers,
    signal,
  });

  if (!res.ok) {
    throw new Error(`Failed to scan host sources (${res.status})`);
  }

  let finalSummary = { total_files_found: 0, image_matches: 0, stack_matches: 0 };
  const reader = res.body?.getReader();
  if (!reader) return finalSummary;

  const decoder = new TextDecoder();
  let buffer = "";

  while (true) {
    const { done, value } = await reader.read();
    if (done) break;

    buffer += decoder.decode(value, { stream: true });
    const lines = buffer.split("\n\n");
    buffer = lines.pop() || "";

    for (const chunk of lines) {
      const dataLine = chunk.trim();
      if (dataLine.startsWith("data:")) {
        try {
          const raw = dataLine.slice(5).trim();
          const parsed: SourceScanProgress = JSON.parse(raw);
          if (onProgress) onProgress(parsed);
          finalSummary = {
            total_files_found: parsed.files_found || finalSummary.total_files_found,
            image_matches: parsed.matches_made || finalSummary.image_matches,
            stack_matches: 0,
          };
        } catch {
          // ignore malformed SSE line
        }
      }
    }
  }

  return finalSummary;
}

// Docker Hub Image Updates
export async function checkImageUpdates(
  serverId: number,
  imageIdOrTag?: string
): Promise<ImageUpdateInfo | { data: ImageUpdateInfo[] }> {
  const headers: Record<string, string> = {
    "X-Server-ID": serverId.toString(),
  };
  const url = imageIdOrTag
    ? `/api/docker/images/updates?id=${encodeURIComponent(imageIdOrTag)}`
    : `/api/docker/images/updates`;
  return api.get<ImageUpdateInfo | { data: ImageUpdateInfo[] }>(url, { headers });
}

export async function updateImage(payload: UpdateImageRequest): Promise<UpdateImageResult> {
  const headers: Record<string, string> = {
    "X-Server-ID": payload.server_id.toString(),
  };
  return api.post<UpdateImageResult>("/api/docker/images/update", payload, { headers });
}

// ==========================================
// Plugin System & Store APIs
// ==========================================

export async function getPlugins(): Promise<{ plugins: InstalledPlugin[]; ui_extensions: PluginUIExtensions }> {
  return api.get<{ plugins: InstalledPlugin[]; ui_extensions: PluginUIExtensions }>("/api/plugins");
}

export async function getStorePlugins(): Promise<{ plugins: PluginCatalogItem[] }> {
  return api.get<{ plugins: PluginCatalogItem[] }>("/api/plugins/store");
}

export async function inspectPluginUpload(file: File): Promise<PluginInspectResponse> {
  const buf = await file.arrayBuffer();
  const blob = new Blob([buf], { type: file.type || "application/octet-stream" });
  const formData = new FormData();
  formData.append("file", blob, file.name);
  const baseUrl = getBaseApiUrl();
  const token = getToken();
  const headers: Record<string, string> = {};
  if (token) headers["Authorization"] = `Bearer ${token}`;

  const res = await fetch(`${baseUrl}/api/plugins/inspect-upload`, {
    method: "POST",
    headers,
    body: formData,
  });

  handleUnauthorized(res.status, "/api/plugins/inspect-upload");
  if (!res.ok) {
    const err = await res.json().catch(() => ({}));
    throw new ApiError(err.error || `Falha ao inspecionar plugin (${res.status})`, res.status, err);
  }
  return res.json();
}

export async function inspectPluginURL(url: string): Promise<PluginInspectResponse> {
  return api.post<PluginInspectResponse>("/api/plugins/inspect-url", { url });
}

export async function inspectPluginDirectory(path: string): Promise<PluginInspectResponse> {
  return api.post<PluginInspectResponse>("/api/plugins/inspect-directory", { path });
}

export async function installPluginUpload(
  file: File,
  expectedSHA256?: string,
  permissions?: string[],
  enableImmediately?: boolean
): Promise<InstalledPlugin> {
  const buf = await file.arrayBuffer();
  const blob = new Blob([buf], { type: file.type || "application/octet-stream" });
  const formData = new FormData();
  formData.append("file", blob, file.name);
  if (expectedSHA256) formData.append("expected_sha256", expectedSHA256);
  if (permissions) formData.append("permissions", JSON.stringify(permissions));
  if (enableImmediately) formData.append("enable_immediately", "true");

  const baseUrl = getBaseApiUrl();
  const token = getToken();
  const headers: Record<string, string> = {};
  if (token) headers["Authorization"] = `Bearer ${token}`;

  try {
    const res = await fetch(`${baseUrl}/api/plugins/install-upload`, {
      method: "POST",
      headers,
      body: formData,
    });

    handleUnauthorized(res.status, "/api/plugins/install-upload");
    if (!res.ok) {
      const err = await res.json().catch(() => ({}));
      throw new ApiError(err.error || `Falha ao instalar plugin (${res.status})`, res.status, err);
    }
    return res.json();
  } catch (err) {
    if (err instanceof ApiError) {
      throw err;
    }
    // If browser dropped the HTTP connection during a long container build, poll /api/plugins briefly
    // because the backend continues building and activating the plugin in the background.
    for (let attempt = 0; attempt < 15; attempt++) {
      await new Promise((r) => setTimeout(r, 2000));
      try {
        const listRes = await getPlugins();
        if (listRes?.plugins?.length) {
          const recent = listRes.plugins[0];
          if (recent && (recent.status === "enabled" || recent.status === "installed")) {
            return recent;
          }
        }
      } catch {
        // ignore transient poll error
      }
    }
    throw err;
  }
}

export async function installPluginURL(
  url: string,
  expectedSHA256?: string,
  grantedPermissions?: string[],
  enableImmediately?: boolean
): Promise<InstalledPlugin> {
  return api.post<InstalledPlugin>("/api/plugins/install-url", {
    url,
    expected_sha256: expectedSHA256,
    granted_permissions: grantedPermissions,
    enable_immediately: enableImmediately,
  });
}

export async function installPluginDirectory(
  path: string,
  expectedSHA256?: string,
  grantedPermissions?: string[],
  enableImmediately?: boolean
): Promise<InstalledPlugin> {
  return api.post<InstalledPlugin>("/api/plugins/install-directory", {
    path,
    expected_sha256: expectedSHA256,
    granted_permissions: grantedPermissions,
    enable_immediately: enableImmediately,
  });
}

export async function enablePlugin(pluginId: string): Promise<{ message: string }> {
  return api.post<{ message: string }>(`/api/plugins/${encodeURIComponent(pluginId)}/enable`);
}

export async function disablePlugin(pluginId: string): Promise<{ message: string }> {
  return api.post<{ message: string }>(`/api/plugins/${encodeURIComponent(pluginId)}/disable`);
}

export async function setPluginGlobal(
  pluginId: string,
  enabledForAll: boolean
): Promise<{ message: string; enabled_for_all: boolean }> {
  return api.put<{ message: string; enabled_for_all: boolean }>(
    `/api/plugins/${encodeURIComponent(pluginId)}/global`,
    { enabled_for_all: enabledForAll }
  );
}

export async function rebuildPlugin(pluginId: string): Promise<{ message: string; result: any }> {
  return api.post<{ message: string; result: any }>(`/api/plugins/${encodeURIComponent(pluginId)}/rebuild`);
}

export async function deletePlugin(pluginId: string): Promise<{ message: string }> {
  return api.delete<{ message: string }>(`/api/plugins/${encodeURIComponent(pluginId)}`);
}

export async function callPlugin<T = any>(pluginId: string, action: string, payload?: any): Promise<PluginCallResponse<T>> {
  return api.post<PluginCallResponse<T>>(`/api/plugins/${encodeURIComponent(pluginId)}/call`, {
    action,
    payload,
  });
}

export async function getPluginWorkerJS(pluginId: string): Promise<string> {
  const baseUrl = getBaseApiUrl();
  const token = getToken();
  const headers: Record<string, string> = {};
  if (token) headers["Authorization"] = `Bearer ${token}`;

  const res = await fetch(`${baseUrl}/api/plugins/${encodeURIComponent(pluginId)}/worker.js`, {
    headers,
  });
  handleUnauthorized(res.status, `/api/plugins/${encodeURIComponent(pluginId)}/worker.js`);
  if (!res.ok) {
    throw new ApiError(`Falha ao obter worker.js do plugin (${res.status})`, res.status);
  }
  return res.text();
}

export async function getCatalogSources(): Promise<PluginCatalogSource[]> {
  return api.get<PluginCatalogSource[]>("/api/plugins/catalogs");
}

export async function addCatalogSource(name: string, url: string): Promise<PluginCatalogSource> {
  return api.post<PluginCatalogSource>("/api/plugins/catalogs", { name, url });
}

export async function deleteCatalogSource(id: number): Promise<{ message: string }> {
  return api.delete<{ message: string }>(`/api/plugins/catalogs/${id}`);
}

export async function syncCatalogSource(id: number): Promise<any> {
  return api.post<any>(`/api/plugins/catalogs/${id}/sync`);
}

export async function getTrustedKeys(): Promise<PluginTrustedKey[]> {
  return api.get<PluginTrustedKey[]>("/api/plugins/trusted-keys");
}

export async function addTrustedKey(name: string, publicKeyEd25519: string): Promise<PluginTrustedKey> {
  return api.post<PluginTrustedKey>("/api/plugins/trusted-keys", {
    name,
    public_key_ed25519: publicKeyEd25519,
  });
}

export async function deleteTrustedKey(id: number): Promise<{ message: string }> {
  return api.delete<{ message: string }>(`/api/plugins/trusted-keys/${id}`);
}

export async function getAIGuide(): Promise<{ filename: string; content: string }> {
  return api.get<{ filename: string; content: string }>("/api/plugins/ai-guide?format=json");
}

export interface ServerStatusStreamUpdate {
  server_id: number;
  status: "CONNECTED" | "UNREACHABLE" | "CONNECTING" | string;
  version?: string;
  containers_count?: number;
  images_count?: number;
  err_msg?: string;
}

export async function streamServersStatus(
  onUpdate: (update: ServerStatusStreamUpdate) => void,
  signal?: AbortSignal
): Promise<void> {
  const baseUrl = getBaseApiUrl();
  const token = getToken();
  const headers: Record<string, string> = {};
  if (token) {
    headers["Authorization"] = `Bearer ${token}`;
  }

  const response = await fetch(`${baseUrl}/api/docker/servers/status/stream`, {
    method: "GET",
    headers,
    signal,
  });

  handleUnauthorized(response.status, "/api/docker/servers/status/stream");
  if (!response.ok) {
    throw new ApiError(`Failed to stream server statuses (${response.status})`, response.status);
  }

  const reader = response.body?.getReader();
  if (!reader) return;

  const decoder = new TextDecoder();
  let buffer = "";

  while (true) {
    const { done, value } = await reader.read();
    if (done) break;

    buffer += decoder.decode(value, { stream: true });
    const lines = buffer.split("\n");
    buffer = lines.pop() || "";

    for (const line of lines) {
      const trimmed = line.trim();
      if (trimmed.startsWith("data:")) {
        try {
          const jsonStr = trimmed.slice(5).trim();
          const parsed = JSON.parse(jsonStr);
          if (parsed && typeof parsed.server_id === "number") {
            onUpdate(parsed);
          }
        } catch {
          // ignore parse errors
        }
      }
    }
  }
}

// Key Vault Plugin operations
export async function listPluginVaultSecrets(
  pluginId: string,
  payload?: ListVaultSecretsRequest
): Promise<ListVaultSecretsResponse> {
  return api.post<ListVaultSecretsResponse>(
    `/api/plugins/${encodeURIComponent(pluginId)}/vault/secrets/list`,
    payload || {}
  );
}

export async function putPluginVaultSecret(
  pluginId: string,
  payload: PutVaultSecretRequest
): Promise<VaultSecretItem> {
  return api.post<VaultSecretItem>(
    `/api/plugins/${encodeURIComponent(pluginId)}/vault/secrets`,
    payload
  );
}

export async function testPluginVaultConnection(
  pluginId: string,
  payload?: TestVaultConnectionRequest
): Promise<TestVaultConnectionResponse> {
  return api.post<TestVaultConnectionResponse>(
    `/api/plugins/${encodeURIComponent(pluginId)}/vault/test`,
    payload || {}
  );
}

// Native Encrypted Plugin Secrets (AES-256-GCM)
export async function listPluginSecrets(
  pluginId: string
): Promise<ListPluginSecretsResponse> {
  return api.get<ListPluginSecretsResponse>(
    `/api/plugins/${encodeURIComponent(pluginId)}/secrets`
  );
}

export async function putPluginSecret(
  pluginId: string,
  payload: PutPluginSecretRequest
): Promise<PluginSecretMetadata> {
  return api.post<PluginSecretMetadata>(
    `/api/plugins/${encodeURIComponent(pluginId)}/secrets`,
    payload
  );
}

export async function deletePluginSecret(
  pluginId: string,
  name: string
): Promise<{ status: string; name: string }> {
  return api.delete<{ status: string; name: string }>(
    `/api/plugins/${encodeURIComponent(pluginId)}/secrets/${encodeURIComponent(name)}`
  );
}

// User Dashboard Persistence
export async function getDashboardLayout(): Promise<{ user_id: number; layout_json?: string }> {
  return api.get<{ user_id: number; layout_json?: string }>("/api/users/me/dashboard");
}

export async function saveDashboardLayout(layoutJson: string): Promise<{ status: string; layout_json: string }> {
  return api.put<{ status: string; layout_json: string }>("/api/users/me/dashboard", { layout_json: layoutJson });
}

// First-Time Initialization Setup
export async function getSetupStatus(): Promise<SetupStatusResponse> {
  return api.get<SetupStatusResponse>("/api/auth/setup-status");
}

export async function completeInitialSetup(payload: InitialSetupRequest): Promise<AuthResponse> {
  return api.post<AuthResponse>("/api/auth/setup", payload);
}

// System Network, FQDN, Ingress & TLS Certificate Configuration
export async function getNetworkConfig(): Promise<NetworkConfigResponse> {
  return api.get<NetworkConfigResponse>("/api/system/network-config");
}

export async function updateNetworkConfig(payload: UpdateNetworkConfigRequest): Promise<NetworkConfigResponse> {
  return api.put<NetworkConfigResponse>("/api/system/network-config", payload);
}

export async function updateTimeConfig(payload: UpdateTimeConfigRequest): Promise<NetworkConfigResponse> {
  return api.put<NetworkConfigResponse>("/api/system/time-config", payload);
}

export async function regenerateNetworkCertificate(): Promise<NetworkConfigResponse> {
  return api.post<NetworkConfigResponse>("/api/system/network-config/regenerate-cert", {});
}

// System Security Secrets Management (Superadmin)
export async function getSystemSecrets(): Promise<SystemSecretsResponse> {
  return api.get<SystemSecretsResponse>("/api/system/secrets");
}

export async function updateSystemSecrets(payload: UpdateSystemSecretsRequest): Promise<SystemSecretsResponse> {
  return api.put<SystemSecretsResponse>("/api/system/secrets", payload);
}

function serverHeaders(serverId?: number): Record<string, string> {
  return serverId ? { "X-Server-ID": serverId.toString() } : {};
}

// Investigation (admin only)
export async function inspectContainer(id: string, serverId?: number): Promise<unknown> {
  return api.get<unknown>(`/api/docker/containers/${encodeURIComponent(id)}/inspect`, { headers: serverHeaders(serverId) });
}

export async function inspectComposeStack(name: string, serverId?: number): Promise<unknown> {
  return api.get<unknown>(`/api/docker/stacks/${encodeURIComponent(name)}/inspect`, { headers: serverHeaders(serverId) });
}

export async function describeK8sResource(
  kind: "pod" | "deployment",
  namespace: string,
  name: string,
  serverId?: number
): Promise<K8sResourceDescription> {
  return api.get<K8sResourceDescription>(
    `/api/k8s/${kind}s/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}/describe`,
    { headers: serverHeaders(serverId) }
  );
}

// Host Cronjobs
export async function getHostCronjobs(serverId: number): Promise<HostCronjobsResponse> {
  return api.get<HostCronjobsResponse>(`/api/hosts/${serverId}/cronjobs`);
}

export async function createHostCronjob(
  serverId: number,
  payload: CreateHostCronjobPayload
): Promise<{ message: string; target: string; line: string }> {
  const headers: Record<string, string> = {};
  if (payload.sudo_password) headers["X-Sudo-Password"] = payload.sudo_password;
  return api.post<{ message: string; target: string; line: string }>(
    `/api/hosts/${serverId}/cronjobs`,
    payload,
    { headers }
  );
}

export async function updateHostCronjob(
  serverId: number,
  payload: UpdateHostCronjobPayload
): Promise<{ message: string; target: string; line: string }> {
  const headers: Record<string, string> = {};
  if (payload.sudo_password) headers["X-Sudo-Password"] = payload.sudo_password;
  return api.put<{ message: string; target: string; line: string }>(
    `/api/hosts/${serverId}/cronjobs`,
    payload,
    { headers }
  );
}

export async function deleteHostCronjob(
  serverId: number,
  payload: DeleteHostCronjobPayload
): Promise<{ message: string; target: string }> {
  const headers: Record<string, string> = {};
  if (payload.sudo_password) headers["X-Sudo-Password"] = payload.sudo_password;
  return api.delete<{ message: string; target: string }>(
    `/api/hosts/${serverId}/cronjobs`,
    { body: JSON.stringify(payload), headers }
  );
}

// Host Processes (System Monitor)
export async function getHostProcesses(serverId: number): Promise<HostProcessesResponse> {
  return api.get<HostProcessesResponse>(`/api/hosts/${serverId}/processes`);
}

export async function getHostProcessDetails(
  serverId: number,
  pid: number
): Promise<HostProcessDetailsResponse> {
  return api.get<HostProcessDetailsResponse>(`/api/hosts/${serverId}/processes/${pid}/details`);
}

export async function signalHostProcess(
  serverId: number,
  pid: number,
  signal: ProcessSignal,
  sudoPassword?: string
): Promise<{ message: string; pid: number; signal: string }> {
  const headers: Record<string, string> = {};
  if (sudoPassword) headers["X-Sudo-Password"] = sudoPassword;
  return api.post<{ message: string; pid: number; signal: string }>(
    `/api/hosts/${serverId}/processes/${pid}/signal`,
    { signal, sudo_password: sudoPassword || undefined },
    { headers }
  );
}

// Server sharing (admin only)
export async function getServerAccess(serverId: number): Promise<ServerAccess> {
  return api.get<ServerAccess>(`/api/docker/servers/${serverId}/access`);
}

export async function updateServerAccess(serverId: number, userIds: number[]): Promise<ServerAccess> {
  return api.put<ServerAccess>(`/api/docker/servers/${serverId}/access`, { user_ids: userIds });
}

/** Builds an absolute ws(s):// URL for an API path and appends a single-use auth ticket. */
export async function buildWsUrl(path: string): Promise<string> {
  let url = path;
  const baseApi = getBaseApiUrl();
  if (baseApi) {
    url = `${baseApi.replace(/^http/, "ws")}${path}`;
  } else if (typeof window !== "undefined") {
    const protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
    url = `${protocol}//${window.location.host}${path}`;
  }
  const ticket = await getWsTicket();
  if (ticket) {
    url += `${url.includes("?") ? "&" : "?"}ticket=${encodeURIComponent(ticket)}`;
  }
  return url;
}

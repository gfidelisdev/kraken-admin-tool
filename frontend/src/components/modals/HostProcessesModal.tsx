"use client";

import React, { useState, useEffect, useCallback, useMemo } from "react";
import {
  Activity,
  X,
  RefreshCw,
  Search,
  AlertCircle,
  Cpu,
  HardDrive,
  Clock,
  Terminal,
  FileText,
  Network,
  Skull,
  Power,
  RotateCw,
  Pause,
  Play,
  Copy,
  Check,
  Filter,
  ChevronUp,
  ChevronDown,
  ShieldAlert,
  Layers,
} from "lucide-react";
import {
  DockerServer,
  HostProcess,
  HostProcessesResponse,
  HostProcessDetailsResponse,
  ProcessSignal,
} from "@/types";
import {
  getHostProcesses,
  getHostProcessDetails,
  signalHostProcess,
} from "@/lib/api";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { Badge } from "@/components/ui/Badge";
import { Select } from "@/components/ui/Select";
import { useAuth } from "@/context/AuthContext";

interface HostProcessesModalProps {
  isOpen: boolean;
  onClose: () => void;
  server: DockerServer | null;
}

type SortField = "pid" | "user" | "state" | "cpu_percent" | "mem_percent" | "rss_kb" | "elapsed" | "name";
type InspectorTab = "overview" | "logs" | "network";

function formatKB(kb: number): string {
  if (!kb || kb <= 0) return "0 KB";
  if (kb < 1024) return `${kb} KB`;
  const mb = kb / 1024;
  if (mb < 1024) return `${mb.toFixed(1)} MB`;
  return `${(mb / 1024).toFixed(2)} GB`;
}

function formatUptime(seconds: number): string {
  if (!seconds || seconds <= 0) return "-";
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const mins = Math.floor((seconds % 3600) / 60);
  if (days > 0) return `${days}d ${hours}h ${mins}m`;
  if (hours > 0) return `${hours}h ${mins}m`;
  return `${mins}m`;
}

function getStateBadge(state: string, stateRaw: string) {
  switch (state) {
    case "R":
      return (
        <span
          title={`Running (${stateRaw})`}
          className="inline-flex items-center px-1.5 py-0.5 rounded text-[10px] font-mono font-semibold bg-emerald-500/15 text-emerald-400 border border-emerald-500/30"
        >
          {stateRaw || "R"}
        </span>
      );
    case "Z":
      return (
        <span
          title={`Zombie (${stateRaw})`}
          className="inline-flex items-center px-1.5 py-0.5 rounded text-[10px] font-mono font-semibold bg-rose-500/15 text-rose-400 border border-rose-500/30"
        >
          {stateRaw || "Z"}
        </span>
      );
    case "D":
    case "T":
      return (
        <span
          title={state === "D" ? `Uninterruptible I/O (${stateRaw})` : `Stopped (${stateRaw})`}
          className="inline-flex items-center px-1.5 py-0.5 rounded text-[10px] font-mono font-semibold bg-amber-500/15 text-amber-400 border border-amber-500/30"
        >
          {stateRaw || state}
        </span>
      );
    default:
      return (
        <span
          title={`Sleeping / Idle (${stateRaw})`}
          className="inline-flex items-center px-1.5 py-0.5 rounded text-[10px] font-mono font-semibold bg-slate-800 text-slate-300 border border-slate-700"
        >
          {stateRaw || state || "-"}
        </span>
      );
  }
}

export function HostProcessesModal({ isOpen, onClose, server }: HostProcessesModalProps) {
  const { user } = useAuth();
  const canManage = user?.role === "admin" || user?.role === "operator";

  const [data, setData] = useState<HostProcessesResponse | null>(null);
  const [isLoading, setIsLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [autoRefreshSec, setAutoRefreshSec] = useState<number>(0);

  // Filters (all criteria)
  const [search, setSearch] = useState("");
  const [userFilter, setUserFilter] = useState("all");
  const [stateFilter, setStateFilter] = useState("all");
  const [minCpu, setMinCpu] = useState("");
  const [minMemMB, setMinMemMB] = useState("");
  const [sortField, setSortField] = useState<SortField>("rss_kb");
  const [sortDir, setSortDir] = useState<"asc" | "desc">("desc");

  // Process inspector state
  const [selectedProcess, setSelectedProcess] = useState<HostProcess | null>(null);
  const [inspectorTab, setInspectorTab] = useState<InspectorTab>("overview");
  const [details, setDetails] = useState<HostProcessDetailsResponse | null>(null);
  const [isLoadingDetails, setIsLoadingDetails] = useState(false);
  const [detailsError, setDetailsError] = useState<string | null>(null);
  const [copiedLogs, setCopiedLogs] = useState(false);

  // Signal / Kill confirmation state
  const [pendingSignal, setPendingSignal] = useState<{ proc: HostProcess; signal: ProcessSignal } | null>(null);
  const [sudoPassword, setSudoPassword] = useState("");
  const [isSignaling, setIsSignaling] = useState(false);
  const [signalFeedback, setSignalFeedback] = useState<{ type: "success" | "error"; message: string } | null>(null);

  const fetchProcesses = useCallback(async (silent = false) => {
    if (!server?.id) return;
    if (!silent) setIsLoading(true);
    setError(null);
    try {
      const res = await getHostProcesses(server.id);
      setData(res);
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : "Falha ao consultar processos do host");
    } finally {
      if (!silent) setIsLoading(false);
    }
  }, [server?.id]);

  const fetchDetails = useCallback(async (proc: HostProcess) => {
    if (!server?.id || !canManage) return;
    setIsLoadingDetails(true);
    setDetailsError(null);
    try {
      const res = await getHostProcessDetails(server.id, proc.pid);
      setDetails(res);
    } catch (err: unknown) {
      setDetails(null);
      setDetailsError(err instanceof Error ? err.message : "Falha ao inspecionar processo");
    } finally {
      setIsLoadingDetails(false);
    }
  }, [server?.id, canManage]);

  // Initial load & reset when modal opens/changes server
  useEffect(() => {
    if (isOpen && server?.id) {
      setSelectedProcess(null);
      setDetails(null);
      setDetailsError(null);
      setPendingSignal(null);
      setSignalFeedback(null);
      fetchProcesses();
    }
  }, [isOpen, server?.id, fetchProcesses]);

  // Auto-refresh interval
  useEffect(() => {
    if (!isOpen || !server?.id || autoRefreshSec <= 0) return;
    const id = setInterval(() => {
      fetchProcesses(true);
    }, autoRefreshSec * 1000);
    return () => clearInterval(id);
  }, [isOpen, server?.id, autoRefreshSec, fetchProcesses]);

  // Close on Escape
  useEffect(() => {
    if (!isOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        if (pendingSignal) {
          setPendingSignal(null);
        } else {
          onClose();
        }
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [isOpen, pendingSignal, onClose]);

  const processes = useMemo(() => data?.processes ?? [], [data]);

  const uniqueUsers = useMemo(() => {
    const set = new Set<string>();
    for (const p of processes) {
      if (p.user) set.add(p.user);
    }
    return Array.from(set).sort((a, b) => a.localeCompare(b));
  }, [processes]);

  const hasActiveFilters =
    search.trim() !== "" ||
    userFilter !== "all" ||
    stateFilter !== "all" ||
    minCpu.trim() !== "" ||
    minMemMB.trim() !== "";

  const clearFilters = () => {
    setSearch("");
    setUserFilter("all");
    setStateFilter("all");
    setMinCpu("");
    setMinMemMB("");
  };

  const filteredProcesses = useMemo(() => {
    const q = search.trim().toLowerCase();
    const minCpuNum = minCpu.trim() !== "" ? parseFloat(minCpu) : NaN;
    const minMemKB = minMemMB.trim() !== "" ? parseFloat(minMemMB) * 1024 : NaN;

    const list = processes.filter((p) => {
      if (userFilter !== "all" && p.user !== userFilter) return false;
      if (stateFilter !== "all" && p.state !== stateFilter) return false;
      if (!isNaN(minCpuNum) && p.cpu_percent < minCpuNum) return false;
      if (!isNaN(minMemKB) && p.rss_kb < minMemKB) return false;
      if (q) {
        const match =
          String(p.pid).includes(q) ||
          String(p.ppid).includes(q) ||
          p.name.toLowerCase().includes(q) ||
          p.command.toLowerCase().includes(q) ||
          p.user.toLowerCase().includes(q) ||
          p.state_raw.toLowerCase().includes(q);
        if (!match) return false;
      }
      return true;
    });

    const mult = sortDir === "asc" ? 1 : -1;
    return [...list].sort((a, b) => {
      switch (sortField) {
        case "pid":
          return (a.pid - b.pid) * mult;
        case "cpu_percent":
          return (a.cpu_percent - b.cpu_percent) * mult;
        case "mem_percent":
          return (a.mem_percent - b.mem_percent) * mult;
        case "rss_kb":
          return (a.rss_kb - b.rss_kb) * mult;
        case "user":
          return a.user.localeCompare(b.user) * mult;
        case "state":
          return a.state_raw.localeCompare(b.state_raw) * mult;
        case "elapsed":
          return a.elapsed.localeCompare(b.elapsed) * mult;
        case "name":
          return a.name.localeCompare(b.name) * mult;
        default:
          return 0;
      }
    });
  }, [processes, search, userFilter, stateFilter, minCpu, minMemMB, sortField, sortDir]);

  const handleSort = (field: SortField) => {
    if (sortField === field) {
      setSortDir((d) => (d === "asc" ? "desc" : "asc"));
    } else {
      setSortField(field);
      setSortDir(field === "name" || field === "user" || field === "state" ? "asc" : "desc");
    }
  };

  const handleSelectProcess = (proc: HostProcess) => {
    setSelectedProcess(proc);
    setSignalFeedback(null);
    if (canManage) {
      fetchDetails(proc);
    }
  };

  const handleExecuteSignal = async () => {
    if (!server?.id || !pendingSignal) return;
    setIsSignaling(true);
    setSignalFeedback(null);
    try {
      const res = await signalHostProcess(
        server.id,
        pendingSignal.proc.pid,
        pendingSignal.signal,
        sudoPassword || undefined
      );
      setSignalFeedback({
        type: "success",
        message: res.message || `Sinal ${pendingSignal.signal} enviado ao PID ${pendingSignal.proc.pid}`,
      });
      setPendingSignal(null);
      setSudoPassword("");
      setTimeout(() => {
        fetchProcesses(true);
        if (selectedProcess?.pid === pendingSignal.proc.pid && canManage) {
          fetchDetails(selectedProcess);
        }
      }, 600);
    } catch (err: unknown) {
      setSignalFeedback({
        type: "error",
        message: err instanceof Error ? err.message : "Falha ao enviar sinal ao processo",
      });
    } finally {
      setIsSignaling(false);
    }
  };

  const handleCopyLogs = () => {
    if (!details) return;
    const combined = [
      details.journal_logs ? `=== JOURNALCTL ===\n${details.journal_logs}` : "",
      details.stdout_tail ? `=== STDOUT (${details.stdout_target}) ===\n${details.stdout_tail}` : "",
      details.stderr_tail ? `=== STDERR (${details.stderr_target}) ===\n${details.stderr_tail}` : "",
    ]
      .filter(Boolean)
      .join("\n\n");
    if (!combined) return;
    navigator.clipboard.writeText(combined);
    setCopiedLogs(true);
    setTimeout(() => setCopiedLogs(false), 2000);
  };

  if (!isOpen || !server) return null;

  const summary = data?.summary;
  const memPct = summary ? Math.min(100, Math.max(0, summary.mem_percent)) : 0;

  const renderSortIcon = (field: SortField) => {
    if (sortField !== field) return null;
    return sortDir === "asc" ? (
      <ChevronUp className="h-3 w-3 inline ml-0.5 text-sky-400" />
    ) : (
      <ChevronDown className="h-3 w-3 inline ml-0.5 text-sky-400" />
    );
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 backdrop-blur-sm p-3 sm:p-5">
      <div className="w-full max-w-[1400px] h-[90vh] rounded-2xl border border-slate-800 bg-slate-950 shadow-2xl flex flex-col overflow-hidden">
        {/* Header */}
        <div className="flex flex-wrap items-center justify-between gap-3 px-5 py-3.5 border-b border-slate-800 bg-slate-900/60 shrink-0">
          <div className="flex items-center gap-3 min-w-0">
            <div className="h-9 w-9 rounded-xl bg-emerald-500/10 border border-emerald-500/30 flex items-center justify-center shrink-0">
              <Activity className="h-5 w-5 text-emerald-400" />
            </div>
            <div className="min-w-0">
              <h2 className="text-base font-semibold text-white flex items-center gap-2 truncate">
                Monitor de Processos — {server.name}
                {data?.collected_at && (
                  <span className="text-[11px] font-mono font-normal text-slate-400">
                    ({new Date(data.collected_at).toLocaleTimeString()})
                  </span>
                )}
              </h2>
              <p className="text-xs text-slate-400 truncate">
                Inspecione consumo de memória/CPU, leia logs e gerencie processos em execução neste host.
              </p>
            </div>
          </div>

          <div className="flex items-center gap-2">
            <div className="w-36">
              <Select
                value={String(autoRefreshSec)}
                onChange={(e) => setAutoRefreshSec(Number(e.target.value))}
                options={[
                  { value: "0", label: "Auto: Desligado" },
                  { value: "5", label: "Auto: 5s" },
                  { value: "10", label: "Auto: 10s" },
                  { value: "30", label: "Auto: 30s" },
                ]}
              />
            </div>
            <Button
              variant="outline"
              size="sm"
              onClick={() => fetchProcesses()}
              disabled={isLoading}
              className="gap-1.5"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${isLoading ? "animate-spin" : ""}`} />
              Atualizar
            </Button>
            <button
              type="button"
              onClick={onClose}
              className="p-1.5 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800 transition-colors"
              title="Fechar (Esc)"
            >
              <X className="h-5 w-5" />
            </button>
          </div>
        </div>

        {/* System Summary Cards */}
        {summary && (
          <div className="grid grid-cols-2 lg:grid-cols-4 gap-3 px-5 py-3 border-b border-slate-800/80 bg-slate-900/30 shrink-0">
            <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-3">
              <div className="flex items-center justify-between text-[11px] text-slate-400 uppercase tracking-wider">
                <span className="flex items-center gap-1.5">
                  <HardDrive className="h-3.5 w-3.5 text-sky-400" />
                  Memória RAM
                </span>
                <span className="font-mono font-semibold text-slate-200">{memPct.toFixed(1)}%</span>
              </div>
              <div className="mt-1.5 h-1.5 w-full rounded-full bg-slate-800 overflow-hidden">
                <div
                  className={`h-full transition-all ${
                    memPct > 85 ? "bg-rose-500" : memPct > 70 ? "bg-amber-500" : "bg-sky-500"
                  }`}
                  style={{ width: `${memPct}%` }}
                />
              </div>
              <div className="mt-1.5 flex items-center justify-between text-[11px] font-mono text-slate-400">
                <span>
                  {formatKB(summary.mem_used_kb)} / {formatKB(summary.mem_total_kb)}
                </span>
                {summary.swap_total_kb > 0 && (
                  <span>Swap: {formatKB(summary.swap_used_kb)}</span>
                )}
              </div>
            </div>

            <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-3">
              <div className="flex items-center justify-between text-[11px] text-slate-400 uppercase tracking-wider">
                <span className="flex items-center gap-1.5">
                  <Cpu className="h-3.5 w-3.5 text-indigo-400" />
                  CPU & Load Avg
                </span>
                <span className="font-mono text-slate-200">{summary.cpu_cores} cores</span>
              </div>
              <div className="mt-2 font-mono text-sm font-semibold text-white">
                {summary.load_avg_1.toFixed(2)}{" "}
                <span className="text-slate-500 font-normal">/</span>{" "}
                {summary.load_avg_5.toFixed(2)}{" "}
                <span className="text-slate-500 font-normal">/</span>{" "}
                {summary.load_avg_15.toFixed(2)}
              </div>
              <div className="text-[10px] text-slate-500 mt-0.5">1m / 5m / 15m</div>
            </div>

            <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-3">
              <div className="flex items-center justify-between text-[11px] text-slate-400 uppercase tracking-wider">
                <span className="flex items-center gap-1.5">
                  <Layers className="h-3.5 w-3.5 text-emerald-400" />
                  Processos
                </span>
                <span className="font-mono text-white font-semibold">{summary.total_processes}</span>
              </div>
              <div className="mt-2 flex flex-wrap items-center gap-2 text-[11px] font-mono">
                <span className="text-emerald-400">{summary.running_processes} running</span>
                <span className="text-slate-400">{summary.sleeping_processes} sleeping</span>
                {summary.zombie_processes > 0 && (
                  <span className="text-rose-400 font-semibold">{summary.zombie_processes} zombie</span>
                )}
              </div>
            </div>

            <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-3">
              <div className="flex items-center justify-between text-[11px] text-slate-400 uppercase tracking-wider">
                <span className="flex items-center gap-1.5">
                  <Clock className="h-3.5 w-3.5 text-amber-400" />
                  Uptime do Host
                </span>
              </div>
              <div className="mt-2 font-mono text-sm font-semibold text-white">
                {formatUptime(summary.uptime_seconds)}
              </div>
              <div className="text-[10px] text-slate-500 mt-0.5">
                Exibindo {filteredProcesses.length} de {processes.length} processos
              </div>
            </div>
          </div>
        )}

        {/* Filter Bar */}
        <div className="px-5 py-3 border-b border-slate-800/80 bg-slate-950 flex flex-wrap items-center gap-2.5 shrink-0">
          <div className="flex-1 min-w-[220px]">
            <Input
              icon={<Search className="h-3.5 w-3.5" />}
              placeholder="Filtrar por PID, PPID, nome, comando, usuário ou estado..."
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </div>
          <div className="w-40">
            <Select
              value={userFilter}
              onChange={(e) => setUserFilter(e.target.value)}
              options={[
                { value: "all", label: "Usuário: Todos" },
                ...uniqueUsers.map((u) => ({ value: u, label: u })),
              ]}
            />
          </div>
          <div className="w-40">
            <Select
              value={stateFilter}
              onChange={(e) => setStateFilter(e.target.value)}
              options={[
                { value: "all", label: "Estado: Todos" },
                { value: "R", label: "R — Running" },
                { value: "S", label: "S — Sleeping" },
                { value: "D", label: "D — Disk/IO Wait" },
                { value: "Z", label: "Z — Zombie" },
                { value: "T", label: "T — Stopped" },
              ]}
            />
          </div>
          <div className="w-28">
            <Input
              type="number"
              min="0"
              step="0.1"
              placeholder="CPU >= %"
              value={minCpu}
              onChange={(e) => setMinCpu(e.target.value)}
              title="Filtrar por uso mínimo de CPU (%)"
            />
          </div>
          <div className="w-32">
            <Input
              type="number"
              min="0"
              step="1"
              placeholder="RAM >= MB"
              value={minMemMB}
              onChange={(e) => setMinMemMB(e.target.value)}
              title="Filtrar por consumo mínimo de memória RSS (MB)"
            />
          </div>
          {hasActiveFilters && (
            <Button variant="ghost" size="sm" onClick={clearFilters} className="text-xs text-slate-400 hover:text-white gap-1">
              <Filter className="h-3.5 w-3.5" />
              Limpar
            </Button>
          )}
        </div>

        {/* Feedback / Errors */}
        {(error || signalFeedback) && (
          <div className="px-5 pt-3 space-y-2 shrink-0">
            {error && (
              <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 p-3 flex items-start gap-2.5 text-xs text-rose-300">
                <AlertCircle className="h-4 w-4 text-rose-400 shrink-0 mt-0.5" />
                <span>{error}</span>
              </div>
            )}
            {signalFeedback && (
              <div
                className={`rounded-xl border p-3 flex items-center justify-between text-xs ${
                  signalFeedback.type === "success"
                    ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-300"
                    : "border-rose-500/30 bg-rose-500/10 text-rose-300"
                }`}
              >
                <span>{signalFeedback.message}</span>
                <button
                  type="button"
                  onClick={() => setSignalFeedback(null)}
                  className="text-slate-400 hover:text-white ml-2"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>
            )}
          </div>
        )}

        {/* Main Split Body: Process Table + Inspector Panel */}
        <div className="flex-1 min-h-0 flex flex-col lg:flex-row overflow-hidden">
          {/* Process Table */}
          <div className={`flex-1 min-h-0 overflow-auto ${selectedProcess ? "lg:border-r border-slate-800" : ""}`}>
            <table className="w-full text-left border-collapse">
              <thead className="sticky top-0 z-10 bg-slate-900/95 backdrop-blur border-b border-slate-800 text-[11px] uppercase tracking-wider text-slate-400">
                <tr>
                  <th
                    className="py-2.5 px-3 cursor-pointer hover:text-white select-none whitespace-nowrap"
                    onClick={() => handleSort("pid")}
                  >
                    PID {renderSortIcon("pid")}
                  </th>
                  <th
                    className="py-2.5 px-3 cursor-pointer hover:text-white select-none whitespace-nowrap"
                    onClick={() => handleSort("user")}
                  >
                    Usuário {renderSortIcon("user")}
                  </th>
                  <th
                    className="py-2.5 px-2 cursor-pointer hover:text-white select-none whitespace-nowrap"
                    onClick={() => handleSort("state")}
                  >
                    Estado {renderSortIcon("state")}
                  </th>
                  <th
                    className="py-2.5 px-3 cursor-pointer hover:text-white select-none whitespace-nowrap text-right"
                    onClick={() => handleSort("cpu_percent")}
                  >
                    CPU % {renderSortIcon("cpu_percent")}
                  </th>
                  <th
                    className="py-2.5 px-3 cursor-pointer hover:text-white select-none whitespace-nowrap text-right"
                    onClick={() => handleSort("mem_percent")}
                  >
                    MEM % {renderSortIcon("mem_percent")}
                  </th>
                  <th
                    className="py-2.5 px-3 cursor-pointer hover:text-white select-none whitespace-nowrap text-right"
                    onClick={() => handleSort("rss_kb")}
                  >
                    RSS {renderSortIcon("rss_kb")}
                  </th>
                  <th
                    className="py-2.5 px-3 cursor-pointer hover:text-white select-none whitespace-nowrap"
                    onClick={() => handleSort("elapsed")}
                  >
                    Tempo {renderSortIcon("elapsed")}
                  </th>
                  <th
                    className="py-2.5 px-3 cursor-pointer hover:text-white select-none"
                    onClick={() => handleSort("name")}
                  >
                    Processo / Comando {renderSortIcon("name")}
                  </th>
                  <th className="py-2.5 px-3 text-right whitespace-nowrap">Ações</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800/60 text-xs">
                {isLoading && processes.length === 0 ? (
                  <tr>
                    <td colSpan={9} className="py-12 text-center text-slate-400">
                      <RefreshCw className="h-5 w-5 animate-spin mx-auto mb-2 text-sky-400" />
                      Coletando processos do host...
                    </td>
                  </tr>
                ) : filteredProcesses.length === 0 ? (
                  <tr>
                    <td colSpan={9} className="py-12 text-center text-slate-500">
                      Nenhum processo encontrado com os filtros atuais.
                    </td>
                  </tr>
                ) : (
                  filteredProcesses.map((proc) => {
                    const isSelected = selectedProcess?.pid === proc.pid;
                    return (
                      <tr
                        key={proc.pid}
                        onClick={() => handleSelectProcess(proc)}
                        className={`cursor-pointer transition-colors ${
                          isSelected
                            ? "bg-sky-500/15 hover:bg-sky-500/20"
                            : "hover:bg-slate-900/70"
                        }`}
                      >
                        <td className="py-2 px-3 font-mono text-slate-200 whitespace-nowrap">
                          {proc.pid}
                        </td>
                        <td className="py-2 px-3 font-mono text-slate-300 whitespace-nowrap max-w-[110px] truncate" title={proc.user}>
                          {proc.user}
                        </td>
                        <td className="py-2 px-2 whitespace-nowrap">
                          {getStateBadge(proc.state, proc.state_raw)}
                        </td>
                        <td
                          className={`py-2 px-3 font-mono text-right whitespace-nowrap ${
                            proc.cpu_percent >= 50
                              ? "text-rose-400 font-semibold"
                              : proc.cpu_percent >= 15
                                ? "text-amber-400"
                                : "text-slate-300"
                          }`}
                        >
                          {proc.cpu_percent.toFixed(1)}%
                        </td>
                        <td
                          className={`py-2 px-3 font-mono text-right whitespace-nowrap ${
                            proc.mem_percent >= 25
                              ? "text-rose-400 font-semibold"
                              : proc.mem_percent >= 10
                                ? "text-amber-400"
                                : "text-slate-300"
                          }`}
                        >
                          {proc.mem_percent.toFixed(1)}%
                        </td>
                        <td className="py-2 px-3 font-mono text-right text-sky-300 whitespace-nowrap">
                          {formatKB(proc.rss_kb)}
                        </td>
                        <td className="py-2 px-3 font-mono text-slate-400 whitespace-nowrap">
                          {proc.elapsed}
                        </td>
                        <td className="py-2 px-3 max-w-[340px]">
                          <div className="font-medium text-slate-100 truncate" title={proc.name}>
                            {proc.name}
                          </div>
                          <div className="font-mono text-[11px] text-slate-500 truncate" title={proc.command}>
                            {proc.command}
                          </div>
                        </td>
                        <td
                          className="py-2 px-3 text-right whitespace-nowrap"
                          onClick={(e) => e.stopPropagation()}
                        >
                          <div className="inline-flex items-center gap-1">
                            <Button
                              variant="ghost"
                              size="sm"
                              onClick={() => handleSelectProcess(proc)}
                              className="h-7 w-7 p-0 text-slate-400 hover:text-sky-400 hover:bg-sky-500/10"
                              title="Inspecionar processo, output e logs"
                            >
                              <Terminal className="h-3.5 w-3.5" />
                            </Button>
                            {canManage && proc.pid > 1 && (
                              <>
                                <Button
                                  variant="ghost"
                                  size="sm"
                                  onClick={() => {
                                    setPendingSignal({ proc, signal: "SIGTERM" });
                                    setSudoPassword("");
                                  }}
                                  className="h-7 w-7 p-0 text-slate-400 hover:text-amber-400 hover:bg-amber-500/10"
                                  title="Encerrar graciosamente (SIGTERM)"
                                >
                                  <Power className="h-3.5 w-3.5" />
                                </Button>
                                <Button
                                  variant="ghost"
                                  size="sm"
                                  onClick={() => {
                                    setPendingSignal({ proc, signal: "SIGKILL" });
                                    setSudoPassword("");
                                  }}
                                  className="h-7 w-7 p-0 text-slate-400 hover:text-rose-400 hover:bg-rose-500/10"
                                  title="Matar processo à força (SIGKILL / kill -9)"
                                >
                                  <Skull className="h-3.5 w-3.5" />
                                </Button>
                              </>
                            )}
                          </div>
                        </td>
                      </tr>
                    );
                  })
                )}
              </tbody>
            </table>
          </div>

          {/* Right Inspector Panel */}
          {selectedProcess && (
            <div className="w-full lg:w-[460px] xl:w-[520px] h-[45vh] lg:h-full border-t lg:border-t-0 border-slate-800 bg-slate-900/40 flex flex-col shrink-0 overflow-hidden">
              <div className="px-4 py-3 border-b border-slate-800 flex items-center justify-between gap-2 bg-slate-900/70">
                <div className="min-w-0">
                  <div className="flex items-center gap-2">
                    <span className="font-mono text-xs px-1.5 py-0.5 rounded bg-sky-500/15 text-sky-300 border border-sky-500/30">
                      PID {selectedProcess.pid}
                    </span>
                    <span className="text-sm font-semibold text-white truncate">
                      {selectedProcess.name}
                    </span>
                  </div>
                  <div className="text-[11px] text-slate-400 font-mono mt-0.5">
                    PPID: {selectedProcess.ppid} • User: {selectedProcess.user} • RSS: {formatKB(selectedProcess.rss_kb)}
                  </div>
                </div>
                <div className="flex items-center gap-1 shrink-0">
                  {canManage && (
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => fetchDetails(selectedProcess)}
                      disabled={isLoadingDetails}
                      className="h-7 w-7 p-0 text-slate-400 hover:text-white"
                      title="Recarregar detalhes e logs"
                    >
                      <RefreshCw className={`h-3.5 w-3.5 ${isLoadingDetails ? "animate-spin" : ""}`} />
                    </Button>
                  )}
                  <button
                    type="button"
                    onClick={() => setSelectedProcess(null)}
                    className="p-1 text-slate-400 hover:text-white"
                  >
                    <X className="h-4 w-4" />
                  </button>
                </div>
              </div>

              {/* Signal Action Bar */}
              {canManage && selectedProcess.pid > 1 && (
                <div className="px-4 py-2 border-b border-slate-800/80 bg-slate-950/60 flex flex-wrap items-center gap-1.5">
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => setPendingSignal({ proc: selectedProcess, signal: "SIGTERM" })}
                    className="h-7 px-2 text-[11px] border-amber-500/30 text-amber-300 hover:bg-amber-500/10 gap-1"
                  >
                    <Power className="h-3 w-3" />
                    SIGTERM
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => setPendingSignal({ proc: selectedProcess, signal: "SIGKILL" })}
                    className="h-7 px-2 text-[11px] border-rose-500/30 text-rose-300 hover:bg-rose-500/10 gap-1"
                  >
                    <Skull className="h-3 w-3" />
                    SIGKILL (-9)
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => setPendingSignal({ proc: selectedProcess, signal: "SIGHUP" })}
                    className="h-7 px-2 text-[11px] border-slate-700 text-slate-300 hover:bg-slate-800 gap-1"
                  >
                    <RotateCw className="h-3 w-3" />
                    SIGHUP
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() =>
                      setPendingSignal({
                        proc: selectedProcess,
                        signal: selectedProcess.state === "T" ? "SIGCONT" : "SIGSTOP",
                      })
                    }
                    className="h-7 px-2 text-[11px] border-slate-700 text-slate-300 hover:bg-slate-800 gap-1"
                  >
                    {selectedProcess.state === "T" ? (
                      <>
                        <Play className="h-3 w-3" />
                        SIGCONT
                      </>
                    ) : (
                      <>
                        <Pause className="h-3 w-3" />
                        SIGSTOP
                      </>
                    )}
                  </Button>
                </div>
              )}

              {/* Inspector Tabs */}
              <div className="flex items-center border-b border-slate-800 px-3 pt-1.5 gap-1 bg-slate-900/50 text-xs">
                <button
                  type="button"
                  onClick={() => setInspectorTab("overview")}
                  className={`px-3 py-1.5 rounded-t-lg font-medium flex items-center gap-1.5 border-b-2 transition-colors ${
                    inspectorTab === "overview"
                      ? "border-sky-400 text-sky-300 bg-slate-950/60"
                      : "border-transparent text-slate-400 hover:text-slate-200"
                  }`}
                >
                  <Terminal className="h-3.5 w-3.5" />
                  Detalhes
                </button>
                <button
                  type="button"
                  onClick={() => setInspectorTab("logs")}
                  className={`px-3 py-1.5 rounded-t-lg font-medium flex items-center gap-1.5 border-b-2 transition-colors ${
                    inspectorTab === "logs"
                      ? "border-sky-400 text-sky-300 bg-slate-950/60"
                      : "border-transparent text-slate-400 hover:text-slate-200"
                  }`}
                >
                  <FileText className="h-3.5 w-3.5" />
                  Logs & Output
                </button>
                <button
                  type="button"
                  onClick={() => setInspectorTab("network")}
                  className={`px-3 py-1.5 rounded-t-lg font-medium flex items-center gap-1.5 border-b-2 transition-colors ${
                    inspectorTab === "network"
                      ? "border-sky-400 text-sky-300 bg-slate-950/60"
                      : "border-transparent text-slate-400 hover:text-slate-200"
                  }`}
                >
                  <Network className="h-3.5 w-3.5" />
                  Rede & FDs
                  {details && (
                    <span className="text-[10px] font-mono text-slate-500">
                      ({(details.sockets?.length || 0)}/{details.open_fds_count})
                    </span>
                  )}
                </button>
              </div>

              {/* Inspector Tab Content */}
              <div className="flex-1 min-h-0 overflow-auto p-4 space-y-3 text-xs">
                {!canManage ? (
                  <div className="rounded-xl border border-slate-800 bg-slate-950/70 p-4 text-slate-400 space-y-2">
                    <p className="font-medium text-slate-200">Modo somente leitura (Viewer)</p>
                    <p>
                      A inspeção profunda (`/proc`, logs e envio de sinais) é restrita a usuários
                      com papel <strong className="text-slate-200">admin</strong> ou{" "}
                      <strong className="text-slate-200">operator</strong>.
                    </p>
                    <div className="pt-2 font-mono text-[11px] text-slate-300 break-all">
                      {selectedProcess.command}
                    </div>
                  </div>
                ) : isLoadingDetails ? (
                  <div className="py-10 text-center text-slate-400">
                    <RefreshCw className="h-5 w-5 animate-spin mx-auto mb-2 text-sky-400" />
                    Inspecionando /proc/{selectedProcess.pid} e logs...
                  </div>
                ) : detailsError ? (
                  <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 p-3 text-rose-300">
                    {detailsError}
                  </div>
                ) : details ? (
                  <>
                    {inspectorTab === "overview" && (
                      <div className="space-y-3">
                        <div className="rounded-xl border border-slate-800 bg-slate-950/80 p-3 space-y-2 font-mono text-[11px]">
                          <div>
                            <span className="text-slate-500 block">Comando:</span>
                            <code className="text-slate-200 break-all">
                              {details.cmdline || selectedProcess.command}
                            </code>
                          </div>
                          {details.exe && (
                            <div>
                              <span className="text-slate-500 block">Executável (exe):</span>
                              <span className="text-sky-300 break-all">{details.exe}</span>
                            </div>
                          )}
                          {details.cwd && (
                            <div>
                              <span className="text-slate-500 block">Diretório (cwd):</span>
                              <span className="text-slate-300 break-all">{details.cwd}</span>
                            </div>
                          )}
                          {details.systemd_unit && (
                            <div className="flex items-center gap-2 pt-1">
                              <span className="text-slate-500">Systemd Unit:</span>
                              <Badge variant="running">{details.systemd_unit}</Badge>
                            </div>
                          )}
                          <div className="grid grid-cols-2 gap-2 pt-1 border-t border-slate-800/80">
                            <div>
                              <span className="text-slate-500">Threads: </span>
                              <span className="text-slate-200">{details.threads || "-"}</span>
                            </div>
                            <div>
                              <span className="text-slate-500">FDs Abertos: </span>
                              <span className="text-slate-200">{details.open_fds_count}</span>
                            </div>
                            <div>
                              <span className="text-slate-500">RSS: </span>
                              <span className="text-sky-300">{formatKB(selectedProcess.rss_kb)}</span>
                            </div>
                            <div>
                              <span className="text-slate-500">VSZ: </span>
                              <span className="text-slate-300">{formatKB(selectedProcess.vsz_kb)}</span>
                            </div>
                          </div>
                        </div>

                        {details.status_raw && (
                          <div>
                            <div className="text-[11px] font-medium text-slate-400 mb-1">
                              /proc/{details.pid}/status
                            </div>
                            <pre className="rounded-xl border border-slate-800 bg-slate-950 p-3 font-mono text-[11px] text-slate-300 overflow-x-auto whitespace-pre-wrap">
                              {details.status_raw}
                            </pre>
                          </div>
                        )}

                        {details.io_raw && (
                          <div>
                            <div className="text-[11px] font-medium text-slate-400 mb-1">
                              /proc/{details.pid}/io
                            </div>
                            <pre className="rounded-xl border border-slate-800 bg-slate-950 p-3 font-mono text-[11px] text-slate-300 overflow-x-auto whitespace-pre-wrap">
                              {details.io_raw}
                            </pre>
                          </div>
                        )}
                      </div>
                    )}

                    {inspectorTab === "logs" && (
                      <div className="space-y-3">
                        <div className="flex items-center justify-between">
                          <div className="text-[11px] text-slate-400 font-mono space-y-0.5 min-w-0">
                            <div className="truncate" title={details.stdout_target}>
                              stdout → <span className="text-slate-200">{details.stdout_target || "indisponível"}</span>
                            </div>
                            <div className="truncate" title={details.stderr_target}>
                              stderr → <span className="text-slate-200">{details.stderr_target || "indisponível"}</span>
                            </div>
                          </div>
                          {(details.journal_logs || details.stdout_tail || details.stderr_tail) && (
                            <Button
                              variant="outline"
                              size="sm"
                              onClick={handleCopyLogs}
                              className="h-7 px-2 text-[11px] gap-1 shrink-0"
                            >
                              {copiedLogs ? (
                                <>
                                  <Check className="h-3 w-3 text-emerald-400" />
                                  Copiado
                                </>
                              ) : (
                                <>
                                  <Copy className="h-3 w-3" />
                                  Copiar
                                </>
                              )}
                            </Button>
                          )}
                        </div>

                        {details.journal_logs && (
                          <div>
                            <div className="text-[11px] font-medium text-sky-400 mb-1">
                              Journald ({details.systemd_unit ? `unit ${details.systemd_unit}` : `PID ${details.pid}`})
                            </div>
                            <pre className="rounded-xl border border-slate-800 bg-black/80 p-3 font-mono text-[11px] text-slate-200 overflow-x-auto max-h-64 whitespace-pre-wrap break-all">
                              {details.journal_logs}
                            </pre>
                          </div>
                        )}

                        {details.stdout_tail && (
                          <div>
                            <div className="text-[11px] font-medium text-emerald-400 mb-1">
                              Stdout ({details.stdout_target})
                            </div>
                            <pre className="rounded-xl border border-slate-800 bg-black/80 p-3 font-mono text-[11px] text-slate-200 overflow-x-auto max-h-64 whitespace-pre-wrap break-all">
                              {details.stdout_tail}
                            </pre>
                          </div>
                        )}

                        {details.stderr_tail && (
                          <div>
                            <div className="text-[11px] font-medium text-amber-400 mb-1">
                              Stderr ({details.stderr_target})
                            </div>
                            <pre className="rounded-xl border border-slate-800 bg-black/80 p-3 font-mono text-[11px] text-amber-200 overflow-x-auto max-h-64 whitespace-pre-wrap break-all">
                              {details.stderr_tail}
                            </pre>
                          </div>
                        )}

                        {!details.journal_logs && !details.stdout_tail && !details.stderr_tail && (
                          <div className="rounded-xl border border-slate-800 bg-slate-950/70 p-4 text-slate-400">
                            Nenhum log encontrado no <code className="text-slate-200">journalctl</code> e
                            os descritores <code className="text-slate-200">stdout/stderr</code> não apontam
                            para um arquivo regular legível em disco (ex.: pipe, socket ou /dev/null).
                          </div>
                        )}
                      </div>
                    )}

                    {inspectorTab === "network" && (
                      <div className="space-y-3">
                        <div>
                          <div className="text-[11px] font-medium text-sky-400 mb-1">
                            Sockets de Rede ({details.sockets?.length || 0})
                          </div>
                          {details.sockets && details.sockets.length > 0 ? (
                            <pre className="rounded-xl border border-slate-800 bg-slate-950 p-3 font-mono text-[11px] text-slate-200 overflow-x-auto whitespace-pre-wrap break-all">
                              {details.sockets.join("\n")}
                            </pre>
                          ) : (
                            <p className="text-slate-500 text-[11px]">
                              Nenhum socket ativo encontrado para este PID (ou `ss` indisponível).
                            </p>
                          )}
                        </div>

                        <div>
                          <div className="text-[11px] font-medium text-slate-300 mb-1">
                            File Descriptors Abertos ({details.open_fds_count}, máx. 60 exibidos)
                          </div>
                          {details.open_files && details.open_files.length > 0 ? (
                            <pre className="rounded-xl border border-slate-800 bg-slate-950 p-3 font-mono text-[10px] text-slate-300 overflow-x-auto max-h-72 whitespace-pre-wrap break-all">
                              {details.open_files.join("\n")}
                            </pre>
                          ) : (
                            <p className="text-slate-500 text-[11px]">
                              Sem permissão para listar /proc/{details.pid}/fd.
                            </p>
                          )}
                        </div>
                      </div>
                    )}
                  </>
                ) : null}
              </div>
            </div>
          )}
        </div>
      </div>

      {/* Confirmation Overlay for Sending Signals / Killing Process */}
      {pendingSignal && (
        <div className="fixed inset-0 z-[60] flex items-center justify-center bg-black/70 backdrop-blur-sm p-4">
          <div className="w-full max-w-md rounded-2xl border border-slate-800 bg-slate-950 shadow-2xl overflow-hidden">
            <div className="flex items-center justify-between px-5 py-4 border-b border-slate-800">
              <div className="flex items-center gap-2.5">
                <ShieldAlert
                  className={`h-5 w-5 ${
                    pendingSignal.signal === "SIGKILL" ? "text-rose-400" : "text-amber-400"
                  }`}
                />
                <h3 className="text-sm font-semibold text-white">
                  Enviar {pendingSignal.signal} para PID {pendingSignal.proc.pid}?
                </h3>
              </div>
              <button
                type="button"
                onClick={() => setPendingSignal(null)}
                className="text-slate-400 hover:text-white"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <div className="p-5 space-y-4 text-xs">
              <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-3 font-mono space-y-1">
                <div className="text-slate-200 font-semibold">{pendingSignal.proc.name}</div>
                <div className="text-slate-400 break-all">{pendingSignal.proc.command}</div>
                <div className="text-slate-500 pt-1">
                  User: {pendingSignal.proc.user} • RAM: {formatKB(pendingSignal.proc.rss_kb)} • CPU:{" "}
                  {pendingSignal.proc.cpu_percent.toFixed(1)}%
                </div>
              </div>

              {pendingSignal.signal === "SIGKILL" && (
                <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 p-3 text-rose-300">
                  <strong>Atenção:</strong> <code>SIGKILL (-9)</code> encerra o processo
                  imediatamente sem permitir limpeza de recursos ou gravação de dados pendentes.
                </div>
              )}

              <div>
                <label className="block text-xs font-medium text-slate-300 mb-1.5">
                  Senha Sudo (opcional se já salva na política do host)
                </label>
                <Input
                  type="password"
                  value={sudoPassword}
                  onChange={(e) => setSudoPassword(e.target.value)}
                  placeholder="Deixe em branco para usar credencial padrão/salva"
                />
              </div>

              <div className="flex justify-end gap-2 pt-1">
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => setPendingSignal(null)}
                  disabled={isSignaling}
                >
                  Cancelar
                </Button>
                <Button
                  type="button"
                  size="sm"
                  onClick={handleExecuteSignal}
                  disabled={isSignaling}
                  className={
                    pendingSignal.signal === "SIGKILL"
                      ? "bg-rose-600 hover:bg-rose-500 text-white"
                      : "bg-amber-600 hover:bg-amber-500 text-white"
                  }
                >
                  {isSignaling ? "Enviando..." : `Confirmar ${pendingSignal.signal}`}
                </Button>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

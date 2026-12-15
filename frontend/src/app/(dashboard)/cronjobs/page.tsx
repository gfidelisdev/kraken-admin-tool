"use client";

import React, { useState, useEffect, useCallback, useMemo } from "react";
import {
  Clock,
  RefreshCw,
  Search,
  AlertCircle,
  AlertTriangle,
  Filter,
  Server,
  Terminal,
  CalendarClock,
  User as UserIcon,
  Plus,
  Pencil,
  Trash2,
  ShieldAlert,
  X,
} from "lucide-react";
import { getHostCronjobs, createHostCronjob, updateHostCronjob, deleteHostCronjob } from "@/lib/api";
import { HostCronjob, HostCronjobsResponse } from "@/types";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { Badge } from "@/components/ui/Badge";
import { Select } from "@/components/ui/Select";
import {
  Table,
  TableHeader,
  TableRow,
  TableHead,
  SortableTableHead,
  TableBody,
  TableCell,
  TableEmpty,
} from "@/components/ui/Table";
import { SortControl } from "@/components/ui/SortControl";
import { sortItems, SortDirection } from "@/lib/sort";
import { useServer } from "@/context/ServerContext";
import { useAuth } from "@/context/AuthContext";

const SOURCE_LABELS: Record<string, string> = {
  user_crontab: "User Crontab",
  system_crontab: "/etc/crontab",
  cron_d: "/etc/cron.d",
  systemd_timer: "Systemd Timer",
};

const SOURCE_VARIANTS: Record<string, "docker" | "default" | "running" | "pending"> = {
  user_crontab: "docker",
  system_crontab: "default",
  cron_d: "pending",
  systemd_timer: "running",
};

const SCHEDULE_PRESETS = [
  { label: "Every 5m", value: "*/5 * * * *" },
  { label: "Hourly", value: "@hourly" },
  { label: "Daily (02:00)", value: "0 2 * * *" },
  { label: "Weekly", value: "@weekly" },
  { label: "On Reboot", value: "@reboot" },
];

type CreateScope = "user" | "root" | "system_crontab" | "cron_d";

export default function CronjobsPage() {
  const { activeServer } = useServer();
  const { user } = useAuth();
  const canManage = user?.role === "admin" || user?.role === "operator";

  const [data, setData] = useState<HostCronjobsResponse | null>(null);
  const [isLoading, setIsLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [search, setSearch] = useState("");
  const [selectedSource, setSelectedSource] = useState<string>("all");
  const [sortKey, setSortKey] = useState<string>("source");
  const [sortDirection, setSortDirection] = useState<SortDirection>("asc");

  // Create modal state
  const [isCreateOpen, setIsCreateOpen] = useState(false);
  const [createScope, setCreateScope] = useState<CreateScope>("user");
  const [createUser, setCreateUser] = useState("");
  const [createCronDFile, setCreateCronDFile] = useState("");
  const [createSchedule, setCreateSchedule] = useState("0 2 * * *");
  const [createCommand, setCreateCommand] = useState("");
  const [createSudoPassword, setCreateSudoPassword] = useState("");
  const [createError, setCreateError] = useState<string | null>(null);
  const [isCreating, setIsCreating] = useState(false);

  // Edit modal state
  const [editTarget, setEditTarget] = useState<HostCronjob | null>(null);
  const [editUser, setEditUser] = useState("");
  const [editSchedule, setEditSchedule] = useState("");
  const [editCommand, setEditCommand] = useState("");
  const [editSudoPassword, setEditSudoPassword] = useState("");
  const [editConfirmedCritical, setEditConfirmedCritical] = useState(false);
  const [editError, setEditError] = useState<string | null>(null);
  const [isEditing, setIsEditing] = useState(false);

  // Delete modal state
  const [deleteTarget, setDeleteTarget] = useState<HostCronjob | null>(null);
  const [deleteConfirmedCritical, setDeleteConfirmedCritical] = useState(false);
  const [deleteSudoPassword, setDeleteSudoPassword] = useState("");
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [isDeleting, setIsDeleting] = useState(false);

  const handleSort = (key: string) => {
    if (sortKey === key) {
      setSortDirection((prev) => (prev === "asc" ? "desc" : "asc"));
    } else {
      setSortKey(key);
      setSortDirection("asc");
    }
  };

  const fetchCronjobs = useCallback(async () => {
    if (!activeServer?.id) {
      setData(null);
      return;
    }
    setIsLoading(true);
    setError(null);
    try {
      const res = await getHostCronjobs(activeServer.id);
      setData(res);
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : "Failed to load enabled cronjobs";
      setError(message);
    } finally {
      setIsLoading(false);
    }
  }, [activeServer?.id]);

  useEffect(() => {
    fetchCronjobs();
  }, [fetchCronjobs]);

  const cronjobs = useMemo(() => data?.cronjobs ?? [], [data]);

  const filteredCronjobs = useMemo(() => {
    const query = search.trim().toLowerCase();
    const filtered = cronjobs.filter((job) => {
      if (selectedSource !== "all" && job.source !== selectedSource) {
        return false;
      }
      if (!query) return true;
      return (
        job.command.toLowerCase().includes(query) ||
        job.schedule.toLowerCase().includes(query) ||
        job.user.toLowerCase().includes(query) ||
        job.source_file.toLowerCase().includes(query)
      );
    });
    return sortItems(filtered, sortKey as keyof HostCronjob, sortDirection);
  }, [cronjobs, search, selectedSource, sortKey, sortDirection]);

  const openCreateModal = () => {
    setCreateScope("user");
    setCreateUser("");
    setCreateCronDFile("");
    setCreateSchedule("0 2 * * *");
    setCreateCommand("");
    setCreateSudoPassword("");
    setCreateError(null);
    setIsCreateOpen(true);
  };

  const handleCreateSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!activeServer?.id) return;

    setCreateError(null);
    setIsCreating(true);
    try {
      const source =
        createScope === "user" || createScope === "root" ? "user_crontab" : createScope;
      const targetUser =
        createScope === "root"
          ? "root"
          : createScope === "user"
            ? createUser.trim() || undefined
            : createUser.trim() || "root";

      await createHostCronjob(activeServer.id, {
        source,
        cron_d_file: createScope === "cron_d" ? createCronDFile.trim() : undefined,
        user: targetUser,
        schedule: createSchedule.trim(),
        command: createCommand.trim(),
        sudo_password: createSudoPassword || undefined,
      });

      setIsCreateOpen(false);
      await fetchCronjobs();
    } catch (err: unknown) {
      setCreateError(err instanceof Error ? err.message : "Failed to create cronjob");
    } finally {
      setIsCreating(false);
    }
  };

  const openEditModal = (job: HostCronjob) => {
    setEditTarget(job);
    setEditUser(job.user || "");
    setEditSchedule(job.schedule || "");
    setEditCommand(job.command || "");
    setEditSudoPassword("");
    setEditConfirmedCritical(false);
    setEditError(null);
  };

  const handleEditSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!activeServer?.id || !editTarget) return;
    if (editTarget.is_critical && !editConfirmedCritical) return;

    setEditError(null);
    setIsEditing(true);
    try {
      await updateHostCronjob(activeServer.id, {
        source: editTarget.source as "user_crontab" | "system_crontab" | "cron_d",
        source_file: editTarget.source_file,
        user:
          editTarget.source === "user_crontab"
            ? editTarget.user || undefined
            : editUser.trim() || "root",
        old_raw_line: editTarget.raw_line || "",
        schedule: editSchedule.trim(),
        command: editCommand.trim(),
        sudo_password: editSudoPassword || undefined,
      });
      setEditTarget(null);
      await fetchCronjobs();
    } catch (err: unknown) {
      setEditError(err instanceof Error ? err.message : "Failed to update cronjob");
    } finally {
      setIsEditing(false);
    }
  };

  const openDeleteModal = (job: HostCronjob) => {
    setDeleteTarget(job);
    setDeleteConfirmedCritical(false);
    setDeleteSudoPassword("");
    setDeleteError(null);
  };

  const handleDeleteConfirm = async () => {
    if (!activeServer?.id || !deleteTarget) return;
    if (deleteTarget.is_critical && !deleteConfirmedCritical) return;

    setDeleteError(null);
    setIsDeleting(true);
    try {
      await deleteHostCronjob(activeServer.id, {
        source: deleteTarget.source as "user_crontab" | "system_crontab" | "cron_d",
        source_file: deleteTarget.source_file,
        user: deleteTarget.user,
        raw_line: deleteTarget.raw_line || "",
        sudo_password: deleteSudoPassword || undefined,
      });
      setDeleteTarget(null);
      await fetchCronjobs();
    } catch (err: unknown) {
      setDeleteError(err instanceof Error ? err.message : "Failed to delete cronjob");
    } finally {
      setIsDeleting(false);
    }
  };

  const isPrivilegedScope = createScope !== "user";

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold text-white tracking-tight flex items-center gap-2.5">
            <Clock className="h-6 w-6 text-sky-400" />
            Host Cronjobs
          </h1>
          <p className="text-sm text-slate-400 mt-1">
            Active cron jobs and systemd timers detected on{" "}
            <span className="text-slate-200 font-medium">
              {activeServer?.name || "selected host"}
            </span>
            .
          </p>
        </div>

        <div className="flex items-center gap-2">
          {canManage && (
            <Button
              size="sm"
              onClick={openCreateModal}
              disabled={!activeServer}
              className="gap-2"
            >
              <Plus className="h-4 w-4" />
              Add Cronjob
            </Button>
          )}
          <Button
            variant="outline"
            size="sm"
            onClick={fetchCronjobs}
            disabled={isLoading || !activeServer}
            className="gap-2"
          >
            <RefreshCw className={`h-4 w-4 ${isLoading ? "animate-spin" : ""}`} />
            Refresh
          </Button>
        </div>
      </div>

      {/* No active server */}
      {!activeServer && (
        <div className="rounded-xl border border-slate-800 bg-slate-900/50 p-8 text-center">
          <Server className="h-8 w-8 text-slate-500 mx-auto mb-3" />
          <p className="text-sm text-slate-300 font-medium">No host selected</p>
          <p className="text-xs text-slate-500 mt-1">
            Select a host in the top bar to inspect its enabled cronjobs.
          </p>
        </div>
      )}

      {/* Error banner */}
      {error && (
        <div className="rounded-xl border border-red-500/30 bg-red-500/10 p-4 flex items-start gap-3 text-red-300 text-sm">
          <AlertCircle className="h-5 w-5 text-red-400 shrink-0 mt-0.5" />
          <div>
            <p className="font-medium">Failed to query host cronjobs</p>
            <p className="text-xs text-red-300/80 mt-0.5">{error}</p>
          </div>
        </div>
      )}

      {/* Warnings */}
      {data?.warnings && data.warnings.length > 0 && (
        <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 p-3.5 text-xs text-amber-300 space-y-1">
          {data.warnings.map((w, idx) => (
            <p key={idx}>{w}</p>
          ))}
        </div>
      )}

      {/* Filters & Stats */}
      {activeServer && (
        <>
          <div className="grid grid-cols-2 sm:grid-cols-4 gap-3">
            <div className="rounded-xl border border-slate-800 bg-slate-900/60 p-3.5">
              <div className="text-[11px] text-slate-400 uppercase tracking-wider">Total Enabled</div>
              <div className="text-xl font-bold text-white mt-1">{cronjobs.length}</div>
            </div>
            <div className="rounded-xl border border-slate-800 bg-slate-900/60 p-3.5">
              <div className="text-[11px] text-slate-400 uppercase tracking-wider">User Crontabs</div>
              <div className="text-xl font-bold text-sky-400 mt-1">
                {cronjobs.filter((j) => j.source === "user_crontab").length}
              </div>
            </div>
            <div className="rounded-xl border border-slate-800 bg-slate-900/60 p-3.5">
              <div className="text-[11px] text-slate-400 uppercase tracking-wider">System & cron.d</div>
              <div className="text-xl font-bold text-amber-400 mt-1">
                {cronjobs.filter((j) => j.source === "system_crontab" || j.source === "cron_d").length}
              </div>
            </div>
            <div className="rounded-xl border border-slate-800 bg-slate-900/60 p-3.5">
              <div className="text-[11px] text-slate-400 uppercase tracking-wider">Systemd Timers</div>
              <div className="text-xl font-bold text-emerald-400 mt-1">
                {cronjobs.filter((j) => j.source === "systemd_timer").length}
              </div>
            </div>
          </div>

          <div className="flex flex-col sm:flex-row items-stretch sm:items-center gap-3">
            <div className="relative flex-1">
              <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-slate-500" />
              <Input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Filter by command, user, schedule, or file..."
                className="pl-9"
              />
            </div>

            <div className="flex items-center gap-2">
              <Filter className="h-4 w-4 text-slate-500 shrink-0" />
              <Select
                value={selectedSource}
                onChange={(e) => setSelectedSource(e.target.value)}
                className="w-44"
                options={[
                  { value: "all", label: "All Sources" },
                  { value: "user_crontab", label: "User Crontab" },
                  { value: "system_crontab", label: "/etc/crontab" },
                  { value: "cron_d", label: "/etc/cron.d" },
                  { value: "systemd_timer", label: "Systemd Timers" },
                ]}
              />

              <SortControl
                options={[
                  { value: "source", label: "Source" },
                  { value: "user", label: "User" },
                  { value: "schedule", label: "Schedule" },
                  { value: "command", label: "Command" },
                ]}
                currentKey={sortKey}
                currentDirection={sortDirection}
                onKeyChange={(k) => setSortKey(k)}
                onDirectionToggle={() =>
                  setSortDirection((prev) => (prev === "asc" ? "desc" : "asc"))
                }
              />
            </div>
          </div>

          {/* Table */}
          <div className="rounded-xl border border-slate-800 bg-slate-900/40 overflow-hidden">
            <Table>
              <TableHeader>
                <TableRow>
                  <SortableTableHead
                    sortKey="source"
                    currentSortKey={sortKey}
                    currentDirection={sortDirection}
                    onSort={handleSort}
                  >
                    Source
                  </SortableTableHead>
                  <SortableTableHead
                    sortKey="user"
                    currentSortKey={sortKey}
                    currentDirection={sortDirection}
                    onSort={handleSort}
                  >
                    User
                  </SortableTableHead>
                  <SortableTableHead
                    sortKey="schedule"
                    currentSortKey={sortKey}
                    currentDirection={sortDirection}
                    onSort={handleSort}
                  >
                    Schedule
                  </SortableTableHead>
                  <SortableTableHead
                    sortKey="command"
                    currentSortKey={sortKey}
                    currentDirection={sortDirection}
                    onSort={handleSort}
                  >
                    Command / Unit
                  </SortableTableHead>
                  <TableHead>Origin / Timing</TableHead>
                  {canManage && <TableHead className="text-right">Actions</TableHead>}
                </TableRow>
              </TableHeader>
              <TableBody>
                {isLoading && cronjobs.length === 0 ? (
                  <TableEmpty colSpan={canManage ? 6 : 5} message="Probing host cronjobs..." />
                ) : filteredCronjobs.length === 0 ? (
                  <TableEmpty
                    colSpan={canManage ? 6 : 5}
                    message={
                      cronjobs.length === 0
                        ? "No enabled cronjobs or active systemd timers found on this host."
                        : "No cronjobs match your current filter."
                    }
                  />
                ) : (
                  filteredCronjobs.map((job) => {
                    const canDelete = job.source !== "systemd_timer" && Boolean(job.raw_line);
                    return (
                      <TableRow key={job.id}>
                        <TableCell>
                          <div className="flex flex-wrap items-center gap-1.5">
                            <Badge variant={SOURCE_VARIANTS[job.source] || "default"}>
                              {SOURCE_LABELS[job.source] || job.source}
                            </Badge>
                            {job.is_critical && (
                              <span
                                title={job.critical_reason || "Critical system/root cronjob"}
                                className="inline-flex items-center gap-1 text-[10px] font-semibold px-1.5 py-0.5 rounded-full bg-amber-500/10 text-amber-400 border border-amber-500/30"
                              >
                                <AlertTriangle className="h-3 w-3" />
                                Critical
                              </span>
                            )}
                          </div>
                        </TableCell>
                        <TableCell>
                          <span className="inline-flex items-center gap-1.5 text-xs font-mono text-slate-300">
                            <UserIcon className="h-3.5 w-3.5 text-slate-500" />
                            {job.user || "-"}
                          </span>
                        </TableCell>
                        <TableCell>
                          <span className="inline-flex items-center gap-1.5 text-xs font-mono text-sky-300 bg-sky-500/10 border border-sky-500/20 px-2 py-0.5 rounded">
                            <CalendarClock className="h-3.5 w-3.5 shrink-0" />
                            {job.schedule}
                          </span>
                        </TableCell>
                        <TableCell className="max-w-md">
                          <div className="flex items-start gap-1.5">
                            <Terminal className="h-3.5 w-3.5 text-slate-500 shrink-0 mt-0.5" />
                            <code className="text-xs font-mono text-slate-200 break-all">
                              {job.command}
                            </code>
                          </div>
                        </TableCell>
                        <TableCell>
                          <div className="text-xs text-slate-400 font-mono space-y-0.5">
                            <div className="truncate max-w-xs" title={job.source_file}>
                              {job.source_file}
                            </div>
                            {job.next_run && job.next_run !== "n/a" && (
                              <div className="text-[11px] text-emerald-400/90">
                                Next: {job.next_run}
                              </div>
                            )}
                            {job.last_run && job.last_run !== "n/a" && (
                              <div className="text-[11px] text-slate-500">
                                Last: {job.last_run}
                              </div>
                            )}
                          </div>
                        </TableCell>
                        {canManage && (
                          <TableCell className="text-right">
                            {canDelete ? (
                              <div className="inline-flex items-center justify-end gap-1">
                                <Button
                                  variant="ghost"
                                  size="sm"
                                  onClick={() => openEditModal(job)}
                                  title={
                                    job.is_critical
                                      ? `Edit critical cronjob (${job.critical_reason})`
                                      : "Edit cronjob"
                                  }
                                  className="h-8 w-8 p-0 text-slate-400 hover:text-sky-400 hover:bg-sky-500/10"
                                >
                                  <Pencil className="h-4 w-4" />
                                </Button>
                                <Button
                                  variant="ghost"
                                  size="sm"
                                  onClick={() => openDeleteModal(job)}
                                  title={
                                    job.is_critical
                                      ? `Remove critical cronjob (${job.critical_reason})`
                                      : "Remove cronjob"
                                  }
                                  className="h-8 w-8 p-0 text-slate-400 hover:text-red-400 hover:bg-red-500/10"
                                >
                                  <Trash2 className="h-4 w-4" />
                                </Button>
                              </div>
                            ) : (
                              <span className="text-[11px] text-slate-600 font-mono">read-only</span>
                            )}
                          </TableCell>
                        )}
                      </TableRow>
                    );
                  })
                )}
              </TableBody>
            </Table>
          </div>
        </>
      )}

      {/* Create Cronjob Modal */}
      {isCreateOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 backdrop-blur-sm p-4">
          <div className="w-full max-w-lg rounded-2xl border border-slate-800 bg-slate-950 shadow-2xl overflow-hidden">
            <div className="flex items-center justify-between px-5 py-4 border-b border-slate-800">
              <div className="flex items-center gap-2.5">
                <Clock className="h-5 w-5 text-sky-400" />
                <h2 className="text-base font-semibold text-white">Add Cronjob</h2>
              </div>
              <button
                type="button"
                onClick={() => setIsCreateOpen(false)}
                className="text-slate-400 hover:text-white"
              >
                <X className="h-5 w-5" />
              </button>
            </div>

            <form onSubmit={handleCreateSubmit} className="p-5 space-y-4">
              {isPrivilegedScope && (
                <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 p-3 flex items-start gap-2.5 text-xs text-amber-300">
                  <AlertTriangle className="h-4 w-4 text-amber-400 shrink-0 mt-0.5" />
                  <div>
                    <p className="font-semibold">Privileged / System Scope</p>
                    <p className="text-amber-300/80 mt-0.5">
                      This cronjob will execute with elevated or system-wide privileges. Ensure the
                      command and schedule are safe.
                    </p>
                  </div>
                </div>
              )}

              <div>
                <label className="block text-xs font-medium text-slate-300 mb-1.5">
                  Target Scope
                </label>
                <Select
                  value={createScope}
                  onChange={(e) => {
                    const next = e.target.value as CreateScope;
                    setCreateScope(next);
                    if (next === "root" || next === "system_crontab" || next === "cron_d") {
                      if (!createUser) setCreateUser("root");
                    }
                  }}
                  options={[
                    { value: "user", label: "User Crontab (crontab)" },
                    { value: "root", label: "Root Crontab (crontab -u root)" },
                    { value: "system_crontab", label: "System Crontab (/etc/crontab)" },
                    { value: "cron_d", label: "System Drop-in (/etc/cron.d/<file>)" },
                  ]}
                />
              </div>

              {createScope !== "root" && (
                <div>
                  <label className="block text-xs font-medium text-slate-300 mb-1.5">
                    {createScope === "user" ? "Linux User (leave empty for current)" : "Run As User"}
                  </label>
                  <Input
                    value={createUser}
                    onChange={(e) => setCreateUser(e.target.value)}
                    placeholder={createScope === "user" ? "e.g. ubuntu (optional)" : "root"}
                    required={createScope !== "user"}
                  />
                </div>
              )}

              {createScope === "cron_d" && (
                <div>
                  <label className="block text-xs font-medium text-slate-300 mb-1.5">
                    Drop-in File Name (/etc/cron.d/...)
                  </label>
                  <Input
                    value={createCronDFile}
                    onChange={(e) => setCreateCronDFile(e.target.value)}
                    placeholder="e.g. custom-backup"
                    required
                  />
                </div>
              )}

              <div>
                <label className="block text-xs font-medium text-slate-300 mb-1.5">
                  Schedule (5-field cron or @macro)
                </label>
                <Input
                  value={createSchedule}
                  onChange={(e) => setCreateSchedule(e.target.value)}
                  placeholder="0 2 * * *"
                  className="font-mono"
                  required
                />
                <div className="flex flex-wrap gap-1.5 mt-2">
                  {SCHEDULE_PRESETS.map((preset) => (
                    <button
                      key={preset.value}
                      type="button"
                      onClick={() => setCreateSchedule(preset.value)}
                      className="text-[11px] font-mono px-2 py-0.5 rounded border border-slate-800 bg-slate-900 text-slate-300 hover:border-sky-500/40 hover:text-sky-300 transition-colors"
                    >
                      {preset.label}
                    </button>
                  ))}
                </div>
              </div>

              <div>
                <label className="block text-xs font-medium text-slate-300 mb-1.5">
                  Command
                </label>
                <Input
                  value={createCommand}
                  onChange={(e) => setCreateCommand(e.target.value)}
                  placeholder="/usr/local/bin/backup.sh >> /var/log/backup.log 2>&1"
                  className="font-mono"
                  required
                />
              </div>

              {isPrivilegedScope && (
                <div>
                  <label className="block text-xs font-medium text-slate-300 mb-1.5">
                    Sudo Password (optional if saved)
                  </label>
                  <Input
                    type="password"
                    value={createSudoPassword}
                    onChange={(e) => setCreateSudoPassword(e.target.value)}
                    placeholder="Leave blank to use saved host sudo policy"
                  />
                </div>
              )}

              {createError && (
                <div className="rounded-lg border border-red-500/30 bg-red-500/10 p-2.5 text-xs text-red-300">
                  {createError}
                </div>
              )}

              <div className="flex justify-end gap-2 pt-2">
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => setIsCreateOpen(false)}
                  disabled={isCreating}
                >
                  Cancel
                </Button>
                <Button type="submit" disabled={isCreating}>
                  {isCreating ? "Saving..." : "Create Cronjob"}
                </Button>
              </div>
            </form>
          </div>
        </div>
      )}

      {/* Edit Cronjob Modal */}
      {editTarget && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 backdrop-blur-sm p-4">
          <div className="w-full max-w-lg rounded-2xl border border-slate-800 bg-slate-950 shadow-2xl overflow-hidden">
            <div className="flex items-center justify-between px-5 py-4 border-b border-slate-800">
              <div className="flex items-center gap-2.5">
                <Pencil className="h-5 w-5 text-sky-400" />
                <h2 className="text-base font-semibold text-white">Edit Cronjob</h2>
              </div>
              <button
                type="button"
                onClick={() => setEditTarget(null)}
                className="text-slate-400 hover:text-white"
              >
                <X className="h-5 w-5" />
              </button>
            </div>

            <form onSubmit={handleEditSubmit} className="p-5 space-y-4">
              {editTarget.is_critical && (
                <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 p-3 flex items-start gap-2.5 text-xs text-amber-300">
                  <AlertTriangle className="h-4 w-4 text-amber-400 shrink-0 mt-0.5" />
                  <div>
                    <p className="font-semibold">Warning: Critical / System Cronjob</p>
                    <p className="text-amber-300/80 mt-0.5">
                      {editTarget.critical_reason ||
                        "This job runs with elevated/root privileges or manages critical system tasks."}
                    </p>
                  </div>
                </div>
              )}

              <div className="rounded-xl border border-slate-800 bg-slate-900/60 p-3 text-xs font-mono space-y-1">
                <div className="flex items-center justify-between text-slate-400">
                  <span>Source:</span>
                  <span className="text-slate-200">
                    {SOURCE_LABELS[editTarget.source] || editTarget.source}
                  </span>
                </div>
                <div className="flex items-center justify-between text-slate-400">
                  <span>Location:</span>
                  <span className="text-slate-200 truncate max-w-[300px]" title={editTarget.source_file}>
                    {editTarget.source_file}
                  </span>
                </div>
                {editTarget.source === "user_crontab" && (
                  <div className="flex items-center justify-between text-slate-400">
                    <span>User:</span>
                    <span className="text-slate-200">{editTarget.user || "-"}</span>
                  </div>
                )}
              </div>

              {editTarget.source !== "user_crontab" && (
                <div>
                  <label className="block text-xs font-medium text-slate-300 mb-1.5">
                    Run As User
                  </label>
                  <Input
                    value={editUser}
                    onChange={(e) => setEditUser(e.target.value)}
                    placeholder="root"
                    required
                  />
                </div>
              )}

              <div>
                <label className="block text-xs font-medium text-slate-300 mb-1.5">
                  Schedule (5-field cron or @macro)
                </label>
                <Input
                  value={editSchedule}
                  onChange={(e) => setEditSchedule(e.target.value)}
                  placeholder="0 2 * * *"
                  className="font-mono"
                  required
                />
                <div className="flex flex-wrap gap-1.5 mt-2">
                  {SCHEDULE_PRESETS.map((preset) => (
                    <button
                      key={preset.value}
                      type="button"
                      onClick={() => setEditSchedule(preset.value)}
                      className="text-[11px] font-mono px-2 py-0.5 rounded border border-slate-800 bg-slate-900 text-slate-300 hover:border-sky-500/40 hover:text-sky-300 transition-colors"
                    >
                      {preset.label}
                    </button>
                  ))}
                </div>
              </div>

              <div>
                <label className="block text-xs font-medium text-slate-300 mb-1.5">
                  Command
                </label>
                <Input
                  value={editCommand}
                  onChange={(e) => setEditCommand(e.target.value)}
                  placeholder="/usr/local/bin/backup.sh >> /var/log/backup.log 2>&1"
                  className="font-mono"
                  required
                />
              </div>

              {(editTarget.source !== "user_crontab" || editTarget.user === "root") && (
                <div>
                  <label className="block text-xs font-medium text-slate-300 mb-1.5">
                    Sudo Password (optional if saved)
                  </label>
                  <Input
                    type="password"
                    value={editSudoPassword}
                    onChange={(e) => setEditSudoPassword(e.target.value)}
                    placeholder="Leave blank to use saved host sudo policy"
                  />
                </div>
              )}

              {editTarget.is_critical && (
                <label className="flex items-start gap-2.5 text-xs text-slate-300 cursor-pointer select-none">
                  <input
                    type="checkbox"
                    checked={editConfirmedCritical}
                    onChange={(e) => setEditConfirmedCritical(e.target.checked)}
                    className="mt-0.5 rounded border-slate-700 bg-slate-900 text-sky-500 focus:ring-sky-500"
                  />
                  <span>
                    I understand this is a critical/root/system cronjob and want to save these
                    changes.
                  </span>
                </label>
              )}

              {editError && (
                <div className="rounded-lg border border-red-500/30 bg-red-500/10 p-2.5 text-xs text-red-300">
                  {editError}
                </div>
              )}

              <div className="flex justify-end gap-2 pt-2">
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => setEditTarget(null)}
                  disabled={isEditing}
                >
                  Cancel
                </Button>
                <Button
                  type="submit"
                  disabled={isEditing || (Boolean(editTarget.is_critical) && !editConfirmedCritical)}
                >
                  {isEditing ? "Saving..." : "Save Changes"}
                </Button>
              </div>
            </form>
          </div>
        </div>
      )}

      {/* Delete Cronjob Confirmation Modal */}
      {deleteTarget && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 backdrop-blur-sm p-4">
          <div className="w-full max-w-lg rounded-2xl border border-slate-800 bg-slate-950 shadow-2xl overflow-hidden">
            <div className="flex items-center justify-between px-5 py-4 border-b border-slate-800">
              <div className="flex items-center gap-2.5">
                <ShieldAlert
                  className={`h-5 w-5 ${
                    deleteTarget.is_critical ? "text-red-400" : "text-amber-400"
                  }`}
                />
                <h2 className="text-base font-semibold text-white">Remove Cronjob</h2>
              </div>
              <button
                type="button"
                onClick={() => setDeleteTarget(null)}
                className="text-slate-400 hover:text-white"
              >
                <X className="h-5 w-5" />
              </button>
            </div>

            <div className="p-5 space-y-4">
              {deleteTarget.is_critical && (
                <div className="rounded-xl border border-red-500/40 bg-red-500/10 p-3.5 flex items-start gap-3 text-xs text-red-200">
                  <AlertTriangle className="h-5 w-5 text-red-400 shrink-0 mt-0.5" />
                  <div>
                    <p className="font-semibold text-red-300">
                      Warning: Critical / System Cronjob
                    </p>
                    <p className="mt-1 text-red-200/90">
                      Reason: <strong>{deleteTarget.critical_reason}</strong>. Removing this entry
                      may disrupt backups, certificate renewals, or system maintenance.
                    </p>
                  </div>
                </div>
              )}

              <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-3 space-y-1.5 text-xs font-mono">
                <div className="text-slate-400">
                  Origin: <span className="text-slate-200">{deleteTarget.source_file}</span>
                </div>
                <div className="text-slate-400">
                  User: <span className="text-slate-200">{deleteTarget.user || "-"}</span>
                </div>
                <div className="text-slate-400">
                  Schedule: <span className="text-sky-300">{deleteTarget.schedule}</span>
                </div>
                <div className="text-slate-400 break-all">
                  Command: <span className="text-slate-200">{deleteTarget.command}</span>
                </div>
              </div>

              {deleteTarget.is_critical && (
                <label className="flex items-start gap-2.5 text-xs text-slate-300 cursor-pointer select-none">
                  <input
                    type="checkbox"
                    checked={deleteConfirmedCritical}
                    onChange={(e) => setDeleteConfirmedCritical(e.target.checked)}
                    className="mt-0.5 rounded border-slate-700 bg-slate-900 text-red-500 focus:ring-red-500"
                  />
                  <span>
                    I understand this is a critical/root/system cronjob and want to remove it.
                  </span>
                </label>
              )}

              <div>
                <label className="block text-xs font-medium text-slate-300 mb-1.5">
                  Sudo Password (optional if saved)
                </label>
                <Input
                  type="password"
                  value={deleteSudoPassword}
                  onChange={(e) => setDeleteSudoPassword(e.target.value)}
                  placeholder="Leave blank to use saved host sudo policy"
                />
              </div>

              {deleteError && (
                <div className="rounded-lg border border-red-500/30 bg-red-500/10 p-2.5 text-xs text-red-300">
                  {deleteError}
                </div>
              )}

              <div className="flex justify-end gap-2 pt-2">
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => setDeleteTarget(null)}
                  disabled={isDeleting}
                >
                  Cancel
                </Button>
                <Button
                  type="button"
                  variant="destructive"
                  onClick={handleDeleteConfirm}
                  disabled={
                    isDeleting || (Boolean(deleteTarget.is_critical) && !deleteConfirmedCritical)
                  }
                >
                  {isDeleting ? "Removing..." : "Remove Cronjob"}
                </Button>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

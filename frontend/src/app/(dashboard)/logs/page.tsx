"use client";

import React, { useState, useEffect, useMemo, Suspense } from "react";
import { useSearchParams } from "next/navigation";
import {
  FileText,
  Box,
  Server,
  RefreshCw,
  Loader2,
  SlidersHorizontal,
} from "lucide-react";
import { api } from "@/lib/api";
import { DockerContainer, K8sPod } from "@/types";
import { useWebSocketLogs } from "@/hooks/useWebSocketLogs";
import { useServer } from "@/context/ServerContext";
import { LogViewer } from "@/components/terminal/LogViewer";
import { Button } from "@/components/ui/Button";
import { Select } from "@/components/ui/Select";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/Tabs";

function LogsContent() {
  const { activeServer } = useServer();
  const searchParams = useSearchParams();

  // Query parameters initial state
  const initialSource = searchParams.get("source") || "docker";
  const initialContainer = searchParams.get("container") || "";
  const initialNamespace = searchParams.get("namespace") || "";
  const initialPod = searchParams.get("pod") || "";

  const [source, setSource] = useState<"docker" | "k8s">(
    initialSource === "k8s" ? "k8s" : "docker"
  );

  // Docker states
  const [containers, setContainers] = useState<DockerContainer[]>([]);
  const [selectedContainerId, setSelectedContainerId] = useState<string>(initialContainer);

  // K8s states
  const [pods, setPods] = useState<K8sPod[]>([]);
  const [selectedPodKey, setSelectedPodKey] = useState<string>("");
  const [selectedContainerName, setSelectedContainerName] = useState<string>("");

  // Shared settings
  const [tail, setTail] = useState<string>("100");
  const [isLoadingEntities, setIsLoadingEntities] = useState<boolean>(true);

  // Load containers & pods
  useEffect(() => {
    async function loadData() {
      setIsLoadingEntities(true);
      try {
        const [containersRes, podsRes] = await Promise.allSettled([
          api.get<DockerContainer[]>("/api/docker/containers?all=true"),
          api.get<K8sPod[]>("/api/k8s/pods"),
        ]);

        if (containersRes.status === "fulfilled" && Array.isArray(containersRes.value)) {
          const list = containersRes.value;
          setContainers(list);
          if (list.length > 0 && !initialContainer) {
            setSelectedContainerId(list[0].id);
          } else if (initialContainer) {
            setSelectedContainerId(initialContainer);
          }
        }

        if (podsRes.status === "fulfilled" && Array.isArray(podsRes.value)) {
          const list = podsRes.value;
          setPods(list);
          if (list.length > 0) {
            if (initialPod) {
              const matched = list.find(
                (p) =>
                  p.name === initialPod &&
                  (!initialNamespace || p.namespace === initialNamespace)
              );
              if (matched) {
                setSelectedPodKey(`${matched.namespace}/${matched.name}`);
                if (matched.containers && matched.containers.length > 0) {
                  setSelectedContainerName(matched.containers[0]);
                }
              } else {
                setSelectedPodKey(`${list[0].namespace}/${list[0].name}`);
              }
            } else {
              setSelectedPodKey(`${list[0].namespace}/${list[0].name}`);
              if (list[0].containers && list[0].containers.length > 0) {
                setSelectedContainerName(list[0].containers[0]);
              }
            }
          }
        }
      } catch (err) {
        console.error("Failed to load targets for log stream:", err);
      } finally {
        setIsLoadingEntities(false);
      }
    }
    loadData();
  }, [initialContainer, initialNamespace, initialPod, activeServer?.id]);

  // Determine current active pod object
  const currentPod = useMemo(() => {
    if (!selectedPodKey) return null;
    const [ns, name] = selectedPodKey.split("/");
    return pods.find((p) => p.namespace === ns && p.name === name) || null;
  }, [pods, selectedPodKey]);

  // Automatically update container selector when selected pod changes
  useEffect(() => {
    if (currentPod && currentPod.containers && currentPod.containers.length > 0) {
      if (!currentPod.containers.includes(selectedContainerName)) {
        setSelectedContainerName(currentPod.containers[0]);
      }
    }
  }, [currentPod, selectedContainerName]);

  // Construct WebSocket URL
  const wsUrl = useMemo(() => {
    if (source === "docker") {
      if (!selectedContainerId) return null;
      const serverParam = activeServer?.id ? `&serverId=${activeServer.id}` : "";
      return `/api/ws/docker/logs?containerId=${encodeURIComponent(
        selectedContainerId
      )}&tail=${tail}&follow=true${serverParam}`;
    } else {
      if (!currentPod) return null;
      const cName = selectedContainerName || (currentPod.containers?.[0] ?? "");
      const serverParam = activeServer?.id ? `&serverId=${activeServer.id}` : "";
      return `/api/ws/k8s/logs?namespace=${encodeURIComponent(
        currentPod.namespace
      )}&pod=${encodeURIComponent(currentPod.name)}&container=${encodeURIComponent(
        cName
      )}&tail=${tail}&follow=true${serverParam}`;
    }
  }, [source, selectedContainerId, currentPod, selectedContainerName, tail, activeServer?.id]);

  // WebSocket hook
  const { logs, status, isPaused, togglePause, clearLogs, reconnect } = useWebSocketLogs({
    url: wsUrl,
    autoReconnect: true,
  });

  // Current title for the terminal
  const terminalTitle = useMemo(() => {
    if (source === "docker") {
      const c = containers.find((item) => item.id === selectedContainerId);
      const name = c?.names?.[0]?.replace(/^\//, "") || selectedContainerId.slice(0, 12);
      return `docker logs -f ${name || "container"}`;
    } else {
      return `kubectl logs -f ${selectedPodKey || "pod"} ${
        selectedContainerName ? `-c ${selectedContainerName}` : ""
      }`;
    }
  }, [source, selectedContainerId, containers, selectedPodKey, selectedContainerName]);

  return (
    <div className="space-y-6 animate-in fade-in duration-300">
      {/* Header */}
      <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-4">
        <div>
          <div className="flex items-center space-x-2">
            <FileText className="h-6 w-6 text-sky-400" />
            <h1 className="text-2xl font-bold tracking-tight text-white">
              Real-Time Log Stream
            </h1>
          </div>
          <p className="text-xs text-slate-400 mt-1">
            Bi-directional WebSocket streaming for Docker engine and Kubernetes workloads.
          </p>
        </div>

        <Button
          variant="outline"
          size="sm"
          onClick={reconnect}
          className="text-xs"
        >
          <RefreshCw className="mr-1.5 h-3.5 w-3.5" />
          Reconnect
        </Button>
      </div>

      {/* Target Selector Toolbar */}
      <div className="rounded-xl border border-slate-800 bg-slate-900/60 p-4 space-y-4">
        {/* Source Toggle */}
        <div className="flex flex-wrap items-center justify-between gap-4">
          <Tabs
            value={source}
            onValueChange={(val) => setSource(val as "docker" | "k8s")}
          >
            <TabsList>
              <TabsTrigger value="docker" className="text-xs">
                <Box className="mr-1.5 h-3.5 w-3.5 text-sky-400" />
                Docker Containers
              </TabsTrigger>
              <TabsTrigger value="k8s" className="text-xs">
                <Server className="mr-1.5 h-3.5 w-3.5 text-indigo-400" />
                Kubernetes Pods
              </TabsTrigger>
            </TabsList>
          </Tabs>

          {/* Tail Selector */}
          <div className="flex items-center space-x-2">
            <span className="text-xs text-slate-400 flex items-center gap-1 font-medium">
              <SlidersHorizontal className="h-3.5 w-3.5" />
              Tail lines:
            </span>
            <div className="w-24">
              <Select
                value={tail}
                onChange={(e) => setTail(e.target.value)}
                options={[
                  { label: "50 lines", value: "50" },
                  { label: "100 lines", value: "100" },
                  { label: "250 lines", value: "250" },
                  { label: "500 lines", value: "500" },
                  { label: "1000 lines", value: "1000" },
                ]}
              />
            </div>
          </div>
        </div>

        {/* Dynamic target select dropdowns */}
        {isLoadingEntities ? (
          <div className="flex items-center space-x-2 text-xs text-slate-400 py-2">
            <Loader2 className="h-4 w-4 animate-spin text-sky-400" />
            <span>Discovering targets...</span>
          </div>
        ) : source === "docker" ? (
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 pt-1">
            <Select
              label="Select Docker Container"
              value={selectedContainerId}
              onChange={(e) => setSelectedContainerId(e.target.value)}
              options={
                containers.length === 0
                  ? [{ label: "No containers available", value: "" }]
                  : containers.map((c) => ({
                      label: `${c.names?.[0]?.replace(/^\//, "") || c.id.slice(0, 12)} (${
                        c.image
                      }) [${c.state}]`,
                      value: c.id,
                    }))
              }
            />
          </div>
        ) : (
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 pt-1">
            <Select
              label="Select Kubernetes Pod"
              value={selectedPodKey}
              onChange={(e) => setSelectedPodKey(e.target.value)}
              options={
                pods.length === 0
                  ? [{ label: "No pods found in cluster", value: "" }]
                  : pods.map((p) => ({
                      label: `${p.namespace} / ${p.name} [${p.status}]`,
                      value: `${p.namespace}/${p.name}`,
                    }))
              }
            />

            {currentPod && currentPod.containers && currentPod.containers.length > 1 && (
              <Select
                label="Select Container in Pod"
                value={selectedContainerName}
                onChange={(e) => setSelectedContainerName(e.target.value)}
                options={currentPod.containers.map((c) => ({
                  label: c,
                  value: c,
                }))}
              />
            )}
          </div>
        )}
      </div>

      {/* Terminal Visualizer */}
      <LogViewer
        logs={logs}
        status={status}
        isPaused={isPaused}
        onTogglePause={togglePause}
        onClear={clearLogs}
        title={terminalTitle}
      />
    </div>
  );
}

export default function LogsPage() {
  return (
    <Suspense
      fallback={
        <div className="flex h-64 items-center justify-center">
          <Loader2 className="h-8 w-8 animate-spin text-sky-400" />
        </div>
      }
    >
      <LogsContent />
    </Suspense>
  );
}

package host

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/kraken/admin-tool/backend/internal/audit"
	"github.com/kraken/admin-tool/backend/internal/auth"
)

// HostProcess represents a single running process on a host.
type HostProcess struct {
	PID        int     `json:"pid"`
	PPID       int     `json:"ppid"`
	User       string  `json:"user"`
	State      string  `json:"state"`      // Normalized single-char state: R, S, D, Z, T, I, etc.
	StateRaw   string  `json:"state_raw"`  // Full ps STAT flags (e.g., Ssl, R+, Z)
	CPUPercent float64 `json:"cpu_percent"`
	MemPercent float64 `json:"mem_percent"`
	RSSKB      int64   `json:"rss_kb"`
	VSZKB      int64   `json:"vsz_kb"`
	Elapsed    string  `json:"elapsed"`
	Name       string  `json:"name"`
	Command    string  `json:"command"`
}

// HostSystemSummary holds host-level CPU/memory/load/process counters.
type HostSystemSummary struct {
	CPUCores          int     `json:"cpu_cores"`
	LoadAvg1          float64 `json:"load_avg_1"`
	LoadAvg5          float64 `json:"load_avg_5"`
	LoadAvg15         float64 `json:"load_avg_15"`
	MemTotalKB        int64   `json:"mem_total_kb"`
	MemUsedKB         int64   `json:"mem_used_kb"`
	MemAvailableKB    int64   `json:"mem_available_kb"`
	MemPercent        float64 `json:"mem_percent"`
	SwapTotalKB       int64   `json:"swap_total_kb"`
	SwapUsedKB        int64   `json:"swap_used_kb"`
	UptimeSeconds     int64   `json:"uptime_seconds"`
	TotalProcesses    int     `json:"total_processes"`
	RunningProcesses  int     `json:"running_processes"`
	SleepingProcesses int     `json:"sleeping_processes"`
	ZombieProcesses   int     `json:"zombie_processes"`
}

// HostProcessesResponse is returned by GET /api/hosts/{id}/processes.
type HostProcessesResponse struct {
	ServerID    uint              `json:"server_id"`
	ServerName  string            `json:"server_name"`
	Summary     HostSystemSummary `json:"summary"`
	Processes   []HostProcess     `json:"processes"`
	Warnings    []string          `json:"warnings,omitempty"`
	CollectedAt time.Time         `json:"collected_at"`
}

// HostProcessDetailsResponse is returned by GET /api/hosts/{id}/processes/{pid}/details.
type HostProcessDetailsResponse struct {
	ServerID     uint      `json:"server_id"`
	ServerName   string    `json:"server_name"`
	PID          int       `json:"pid"`
	Exe          string    `json:"exe,omitempty"`
	Cwd          string    `json:"cwd,omitempty"`
	Cmdline      string    `json:"cmdline,omitempty"`
	SystemdUnit  string    `json:"systemd_unit,omitempty"`
	Threads      int       `json:"threads"`
	OpenFDsCount int       `json:"open_fds_count"`
	StdoutTarget string    `json:"stdout_target,omitempty"`
	StderrTarget string    `json:"stderr_target,omitempty"`
	StatusRaw    string    `json:"status_raw,omitempty"`
	IORaw        string    `json:"io_raw,omitempty"`
	Sockets      []string  `json:"sockets,omitempty"`
	OpenFiles    []string  `json:"open_files,omitempty"`
	JournalLogs  string    `json:"journal_logs,omitempty"`
	StdoutTail   string    `json:"stdout_tail,omitempty"`
	StderrTail   string    `json:"stderr_tail,omitempty"`
	CollectedAt  time.Time `json:"collected_at"`
}

// SignalProcessRequest is the payload for POST /api/hosts/{id}/processes/{pid}/signal.
type SignalProcessRequest struct {
	Signal       string `json:"signal"` // SIGTERM | SIGKILL | SIGHUP | SIGINT | SIGSTOP | SIGCONT
	SudoPassword string `json:"sudo_password,omitempty"`
}

var allowedProcessSignals = map[string]bool{
	"SIGTERM": true,
	"SIGKILL": true,
	"SIGHUP":  true,
	"SIGINT":  true,
	"SIGSTOP": true,
	"SIGCONT": true,
}

var systemdUnitRegex = regexp.MustCompile(`([A-Za-z0-9@._-]+\.(?:service|scope|timer))`)

// ValidateProcessSignal validates that a signal name is in the strict allowlist.
func ValidateProcessSignal(sig string) (string, error) {
	s := strings.ToUpper(strings.TrimSpace(sig))
	if !allowedProcessSignals[s] {
		return "", fmt.Errorf("unsupported signal '%s': allowed signals are SIGTERM, SIGKILL, SIGHUP, SIGINT, SIGSTOP, SIGCONT", sig)
	}
	return s, nil
}

const processesProbeCommand = `sh -c '
PATH="$PATH:/usr/bin:/bin:/usr/sbin:/sbin:/usr/local/bin:/usr/local/sbin"
echo "===CPUS==="
nproc 2>/dev/null || grep -c ^processor /proc/cpuinfo 2>/dev/null || echo 1
echo "===LOADAVG==="
cat /proc/loadavg 2>/dev/null || true
echo "===UPTIME==="
cat /proc/uptime 2>/dev/null || true
echo "===MEMINFO==="
cat /proc/meminfo 2>/dev/null || true
echo "===PROCESSES==="
ps -eo pid=,ppid=,user:32=,stat=,pcpu=,pmem=,rss=,vsz=,etime=,comm=,args= --no-headers 2>/dev/null || ps -eo pid,ppid,user,stat,pcpu,pmem,rss,vsz,etime,comm,args 2>/dev/null | tail -n +2 || true
'`

func buildProcessDetailsCommand(pid int) string {
	return fmt.Sprintf(`sh -c '
PATH="$PATH:/usr/bin:/bin:/usr/sbin:/sbin:/usr/local/bin:/usr/local/sbin"
PID=%d
if [ ! -d "/proc/$PID" ]; then
  echo "===NOT_FOUND==="
  exit 0
fi
echo "===EXE==="
readlink -f "/proc/$PID/exe" 2>/dev/null || true
echo "===CWD==="
readlink -f "/proc/$PID/cwd" 2>/dev/null || true
echo "===CMDLINE==="
tr "\0" " " < "/proc/$PID/cmdline" 2>/dev/null || true
echo ""
echo "===CGROUP==="
cat "/proc/$PID/cgroup" 2>/dev/null || true
echo "===STATUS==="
grep -E "^(Name|State|Tgid|Pid|PPid|Uid|Gid|Threads|VmPeak|VmSize|VmRSS|VmSwap|voluntary_ctxt_switches|nonvoluntary_ctxt_switches):" "/proc/$PID/status" 2>/dev/null || true
echo "===IO==="
cat "/proc/$PID/io" 2>/dev/null || true
echo "===STDOUT_TARGET==="
OUT_TARGET=$(readlink "/proc/$PID/fd/1" 2>/dev/null || true)
echo "$OUT_TARGET"
echo "===STDERR_TARGET==="
ERR_TARGET=$(readlink "/proc/$PID/fd/2" 2>/dev/null || true)
echo "$ERR_TARGET"
echo "===OPEN_FDS==="
ls -l "/proc/$PID/fd" 2>/dev/null | tail -n +2 | head -n 60 || true
echo "===SOCKETS==="
if command -v ss >/dev/null 2>&1; then
  ss -tunap 2>/dev/null | grep "pid=$PID," | head -n 40 || true
fi
echo "===JOURNAL==="
if command -v journalctl >/dev/null 2>&1; then
  JLOG=$(journalctl _PID="$PID" -n 100 --no-pager 2>/dev/null || true)
  if [ -n "$JLOG" ] && [ "$JLOG" != "-- No entries --" ]; then
    echo "$JLOG"
  else
    UNIT=$(grep -oE "[A-Za-z0-9@._-]+\.service" "/proc/$PID/cgroup" 2>/dev/null | head -n 1 || true)
    if [ -n "$UNIT" ]; then
      echo "# systemd unit: $UNIT"
      journalctl -u "$UNIT" -n 100 --no-pager 2>/dev/null || true
    fi
  fi
fi
echo "===STDOUT_TAIL==="
case "$OUT_TARGET" in
  /dev/*|pipe:*|socket:*|anon_inode:*|"") ;;
  /*)
    if [ -f "$OUT_TARGET" ] && [ -r "$OUT_TARGET" ]; then
      tail -n 100 "$OUT_TARGET" 2>/dev/null || true
    fi
    ;;
esac
echo "===STDERR_TAIL==="
case "$ERR_TARGET" in
  /dev/*|pipe:*|socket:*|anon_inode:*|"") ;;
  /*)
    if [ "$ERR_TARGET" != "$OUT_TARGET" ] && [ -f "$ERR_TARGET" ] && [ -r "$ERR_TARGET" ]; then
      tail -n 100 "$ERR_TARGET" 2>/dev/null || true
    fi
    ;;
esac
'`, pid)
}

// ListProcessesHandler probes a host for running processes and system resource summary.
func (h *Handler) ListProcessesHandler(w http.ResponseWriter, r *http.Request) {
	idParam := chi.URLParam(r, "id")
	id, err := strconv.ParseUint(idParam, 10, 32)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid server ID"})
		return
	}

	server, exec, err := h.resolveServerAndExecutor(r, uint(id))
	if err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			status = http.StatusNotFound
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Failed to connect to host: " + err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	stdout, stderr, exitCode, execErr := h.runCronCmd(ctx, r, server, exec, processesProbeCommand, "")
	if execErr != nil && strings.TrimSpace(stdout) == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": fmt.Sprintf("Failed to query host processes (exit %d): %v %s", exitCode, execErr, strings.TrimSpace(stderr)),
		})
		return
	}

	summary, procs := ParseProcessesProbeOutput(stdout)
	resp := HostProcessesResponse{
		ServerID:    server.ID,
		ServerName:  server.Name,
		Summary:     summary,
		Processes:   procs,
		CollectedAt: time.Now().UTC(),
	}
	if strings.TrimSpace(stderr) != "" {
		resp.Warnings = append(resp.Warnings, strings.TrimSpace(stderr))
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// GetProcessDetailsHandler retrieves detailed runtime info, open FDs, sockets, and logs/output for a specific PID.
func (h *Handler) GetProcessDetailsHandler(w http.ResponseWriter, r *http.Request) {
	idParam := chi.URLParam(r, "id")
	id, err := strconv.ParseUint(idParam, 10, 32)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid server ID"})
		return
	}

	pidParam := chi.URLParam(r, "pid")
	pid, err := strconv.Atoi(pidParam)
	if err != nil || pid <= 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid PID"})
		return
	}

	server, exec, err := h.resolveServerAndExecutor(r, uint(id))
	if err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			status = http.StatusNotFound
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Failed to connect to host: " + err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	cmd := buildProcessDetailsCommand(pid)
	stdout, stderr, exitCode, execErr := h.runCronCmd(ctx, r, server, exec, cmd, "")
	if execErr != nil && strings.TrimSpace(stdout) == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": fmt.Sprintf("Failed to inspect process %d (exit %d): %v %s", pid, exitCode, execErr, strings.TrimSpace(stderr)),
		})
		return
	}

	details, found := ParseProcessDetailsOutput(stdout, server.ID, server.Name, pid)
	if !found {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf("Process %d no longer exists on host", pid)})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(details)
}

// SignalProcessHandler sends an allowed POSIX signal (SIGTERM, SIGKILL, SIGHUP, etc.) to a host process.
func (h *Handler) SignalProcessHandler(w http.ResponseWriter, r *http.Request) {
	idParam := chi.URLParam(r, "id")
	id, err := strconv.ParseUint(idParam, 10, 32)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid server ID"})
		return
	}

	pidParam := chi.URLParam(r, "pid")
	pid, err := strconv.Atoi(pidParam)
	if err != nil || pid <= 1 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid or protected PID (PID must be > 1)"})
		return
	}

	var req SignalProcessRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid request payload"})
		return
	}

	if strings.TrimSpace(req.Signal) == "" {
		req.Signal = "SIGTERM"
	}
	sig, err := ValidateProcessSignal(req.Signal)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}

	server, exec, err := h.resolveServerAndExecutor(r, uint(id))
	if err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			status = http.StatusNotFound
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Failed to connect to host: " + err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	shellCmd := fmt.Sprintf("kill -s %s %d", sig, pid)
	stdout, stderr, exitCode, execErr := h.runCronCmd(ctx, r, server, exec, shellCmd, req.SudoPassword)

	username, userID := "system", uint(0)
	if u := auth.GetUserFromContext(r.Context()); u != nil {
		username, userID = u.Username, u.UserID
	}

	target := fmt.Sprintf("%s (PID %d)", server.Name, pid)
	if execErr != nil || exitCode != 0 {
		errMsg := strings.TrimSpace(stderr)
		if errMsg == "" {
			errMsg = strings.TrimSpace(stdout)
		}
		if errMsg == "" && execErr != nil {
			errMsg = execErr.Error()
		}
		if errMsg == "" {
			errMsg = errors.New("unknown kill error").Error()
		}
		audit.Log(h.DB, userID, username, "PROCESS_SIGNAL", "docker_server", target, sig+" -> "+errMsg, "FAILED")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf("Failed to send %s to PID %d (exit %d): %s", sig, pid, exitCode, errMsg)})
		return
	}

	audit.Log(h.DB, userID, username, "PROCESS_SIGNAL", "docker_server", target, sig, "SUCCESS")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"message": fmt.Sprintf("Signal %s sent to PID %d", sig, pid),
		"pid":     pid,
		"signal":  sig,
	})
}

// ParseProcessesProbeOutput parses the structured output of processesProbeCommand.
func ParseProcessesProbeOutput(output string) (HostSystemSummary, []HostProcess) {
	sections := splitProbeSections(output)
	var summary HostSystemSummary

	if cpuStr := strings.TrimSpace(sections["CPUS"]); cpuStr != "" {
		if n, err := strconv.Atoi(cpuStr); err == nil && n > 0 {
			summary.CPUCores = n
		}
	}

	if loadStr := strings.TrimSpace(sections["LOADAVG"]); loadStr != "" {
		fields := strings.Fields(loadStr)
		if len(fields) >= 3 {
			summary.LoadAvg1, _ = strconv.ParseFloat(fields[0], 64)
			summary.LoadAvg5, _ = strconv.ParseFloat(fields[1], 64)
			summary.LoadAvg15, _ = strconv.ParseFloat(fields[2], 64)
		}
	}

	if upStr := strings.TrimSpace(sections["UPTIME"]); upStr != "" {
		fields := strings.Fields(upStr)
		if len(fields) >= 1 {
			if f, err := strconv.ParseFloat(fields[0], 64); err == nil {
				summary.UptimeSeconds = int64(f)
			}
		}
	}

	if memRaw := sections["MEMINFO"]; memRaw != "" {
		var memTotal, memAvail, memFree, buffers, cached, swapTotal, swapFree int64
		scanner := bufio.NewScanner(strings.NewReader(memRaw))
		for scanner.Scan() {
			line := scanner.Text()
			parts := strings.Fields(line)
			if len(parts) < 2 {
				continue
			}
			val, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil {
				continue
			}
			switch parts[0] {
			case "MemTotal:":
				memTotal = val
			case "MemAvailable:":
				memAvail = val
			case "MemFree:":
				memFree = val
			case "Buffers:":
				buffers = val
			case "Cached:":
				cached = val
			case "SwapTotal:":
				swapTotal = val
			case "SwapFree:":
				swapFree = val
			}
		}
		if memAvail == 0 && memTotal > 0 {
			memAvail = memFree + buffers + cached
		}
		summary.MemTotalKB = memTotal
		summary.MemAvailableKB = memAvail
		if memTotal > 0 {
			used := memTotal - memAvail
			if used < 0 {
				used = 0
			}
			summary.MemUsedKB = used
			summary.MemPercent = float64(used) * 100.0 / float64(memTotal)
		}
		summary.SwapTotalKB = swapTotal
		if swapTotal > 0 {
			swapUsed := swapTotal - swapFree
			if swapUsed < 0 {
				swapUsed = 0
			}
			summary.SwapUsedKB = swapUsed
		}
	}

	procs := make([]HostProcess, 0)
	if procRaw := sections["PROCESSES"]; procRaw != "" {
		scanner := bufio.NewScanner(strings.NewReader(procRaw))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			// Expected columns: pid ppid user stat pcpu pmem rss vsz etime comm args...
			fields := strings.Fields(line)
			if len(fields) < 10 {
				continue
			}
			pid, err := strconv.Atoi(fields[0])
			if err != nil || pid <= 0 {
				continue
			}
			ppid, _ := strconv.Atoi(fields[1])
			user := fields[2]
			statRaw := fields[3]
			pcpu, _ := strconv.ParseFloat(fields[4], 64)
			pmem, _ := strconv.ParseFloat(fields[5], 64)
			rss, _ := strconv.ParseInt(fields[6], 10, 64)
			vsz, _ := strconv.ParseInt(fields[7], 10, 64)
			elapsed := fields[8]
			name := fields[9]
			command := name
			if len(fields) > 10 {
				command = strings.Join(fields[10:], " ")
			}

			state := ""
			if len(statRaw) > 0 {
				state = statRaw[:1]
			}

			procs = append(procs, HostProcess{
				PID:        pid,
				PPID:       ppid,
				User:       user,
				State:      state,
				StateRaw:   statRaw,
				CPUPercent: pcpu,
				MemPercent: pmem,
				RSSKB:      rss,
				VSZKB:      vsz,
				Elapsed:    elapsed,
				Name:       name,
				Command:    command,
			})

			summary.TotalProcesses++
			switch state {
			case "R":
				summary.RunningProcesses++
			case "S", "I", "D":
				summary.SleepingProcesses++
			case "Z":
				summary.ZombieProcesses++
			}
		}
	}

	// Default sort by memory usage descending, then CPU descending
	sort.SliceStable(procs, func(i, j int) bool {
		if procs[i].RSSKB != procs[j].RSSKB {
			return procs[i].RSSKB > procs[j].RSSKB
		}
		return procs[i].CPUPercent > procs[j].CPUPercent
	})

	return summary, procs
}

// ParseProcessDetailsOutput parses the output of buildProcessDetailsCommand.
func ParseProcessDetailsOutput(output string, serverID uint, serverName string, pid int) (HostProcessDetailsResponse, bool) {
	sections := splitProbeSections(output)
	if _, notFound := sections["NOT_FOUND"]; notFound {
		return HostProcessDetailsResponse{}, false
	}

	resp := HostProcessDetailsResponse{
		ServerID:     serverID,
		ServerName:   serverName,
		PID:          pid,
		Exe:          strings.TrimSpace(sections["EXE"]),
		Cwd:          strings.TrimSpace(sections["CWD"]),
		Cmdline:      strings.TrimSpace(sections["CMDLINE"]),
		StdoutTarget: strings.TrimSpace(sections["STDOUT_TARGET"]),
		StderrTarget: strings.TrimSpace(sections["STDERR_TARGET"]),
		StatusRaw:    strings.TrimSpace(sections["STATUS"]),
		IORaw:        strings.TrimSpace(sections["IO"]),
		JournalLogs:  strings.TrimSpace(sections["JOURNAL"]),
		StdoutTail:   strings.TrimSpace(sections["STDOUT_TAIL"]),
		StderrTail:   strings.TrimSpace(sections["STDERR_TAIL"]),
		CollectedAt:  time.Now().UTC(),
	}

	if cgroup := sections["CGROUP"]; cgroup != "" {
		if m := systemdUnitRegex.FindStringSubmatch(cgroup); len(m) > 1 {
			resp.SystemdUnit = m[1]
		}
	}

	if resp.StatusRaw != "" {
		scanner := bufio.NewScanner(strings.NewReader(resp.StatusRaw))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if strings.HasPrefix(line, "Threads:") {
				parts := strings.Fields(line)
				if len(parts) >= 2 {
					resp.Threads, _ = strconv.Atoi(parts[1])
				}
			}
		}
	}

	if fdsRaw := strings.TrimSpace(sections["OPEN_FDS"]); fdsRaw != "" {
		scanner := bufio.NewScanner(strings.NewReader(fdsRaw))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line != "" {
				resp.OpenFiles = append(resp.OpenFiles, line)
			}
		}
		resp.OpenFDsCount = len(resp.OpenFiles)
	}

	if sockRaw := strings.TrimSpace(sections["SOCKETS"]); sockRaw != "" {
		scanner := bufio.NewScanner(strings.NewReader(sockRaw))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line != "" {
				resp.Sockets = append(resp.Sockets, line)
			}
		}
	}

	return resp, true
}

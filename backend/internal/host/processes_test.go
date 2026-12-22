package host

import (
	"testing"
)

func TestParseProcessesProbeOutput(t *testing.T) {
	sample := `===CPUS===
8
===LOADAVG===
1.25 0.90 0.75 2/412 12345
===UPTIME===
86400.50 650000.12
===MEMINFO===
MemTotal:       16384000 kB
MemFree:         2000000 kB
MemAvailable:    8192000 kB
Buffers:          500000 kB
Cached:          4000000 kB
SwapTotal:       4096000 kB
SwapFree:        3072000 kB
===PROCESSES===
    1     0 root     Ss    0.0  0.1  12800  168000 1-00:00:00 systemd /sbin/init splash
 1024     1 postgres Ssl   4.5 12.4 2031616 4100000 12:30:15 postgres /usr/lib/postgresql/16/bin/postgres -D /var/lib/postgresql/16/main
 2048  1024 appuser  R+   42.1  3.2  524288 1200000 00:45:10 node /usr/bin/node /srv/app/server.js --port 3000
 3099  2048 appuser  Z     0.0  0.0       0       0 00:01:02 defunct [worker] <defunct>
`

	summary, procs := ParseProcessesProbeOutput(sample)

	if summary.CPUCores != 8 {
		t.Errorf("expected 8 CPU cores, got %d", summary.CPUCores)
	}
	if summary.LoadAvg1 != 1.25 || summary.LoadAvg5 != 0.90 || summary.LoadAvg15 != 0.75 {
		t.Errorf("unexpected load avg: %+v", summary)
	}
	if summary.UptimeSeconds != 86400 {
		t.Errorf("expected uptime 86400, got %d", summary.UptimeSeconds)
	}
	if summary.MemTotalKB != 16384000 || summary.MemUsedKB != 8192000 || summary.MemPercent < 49.9 || summary.MemPercent > 50.1 {
		t.Errorf("unexpected memory summary: %+v", summary)
	}
	if summary.SwapTotalKB != 4096000 || summary.SwapUsedKB != 1024000 {
		t.Errorf("unexpected swap summary: %+v", summary)
	}
	if summary.TotalProcesses != 4 || summary.RunningProcesses != 1 || summary.SleepingProcesses != 2 || summary.ZombieProcesses != 1 {
		t.Errorf("unexpected process counts: %+v", summary)
	}

	if len(procs) != 4 {
		t.Fatalf("expected 4 processes, got %d", len(procs))
	}
	// Default sort is RSS descending -> postgres (PID 1024) should be first
	if procs[0].PID != 1024 || procs[0].User != "postgres" || procs[0].RSSKB != 2031616 {
		t.Errorf("expected postgres first by RSS, got %+v", procs[0])
	}
	if procs[1].PID != 2048 || procs[1].State != "R" || procs[1].CPUPercent != 42.1 {
		t.Errorf("unexpected second process: %+v", procs[1])
	}
	if procs[3].State != "Z" {
		t.Errorf("expected zombie process last, got %+v", procs[3])
	}
}

func TestParseProcessDetailsOutput(t *testing.T) {
	sample := `===EXE===
/usr/bin/node
===CWD===
/srv/app
===CMDLINE===
/usr/bin/node /srv/app/server.js --port 3000
===CGROUP===
0::/system.slice/my-app.service
===STATUS===
Name:	node
State:	S (sleeping)
Threads:	11
VmRSS:	  524288 kB
===IO===
rchar: 123456
wchar: 654321
===STDOUT_TARGET===
/var/log/my-app/stdout.log
===STDERR_TARGET===
pipe:[98765]
===OPEN_FDS===
lrwx------ 1 appuser appuser 64 Dec 22 08:00 0 -> /dev/null
l-wx------ 1 appuser appuser 64 Dec 22 08:00 1 -> /var/log/my-app/stdout.log
===SOCKETS===
tcp   LISTEN 0      511    0.0.0.0:3000   0.0.0.0:*    users:(("node",pid=2048,fd=20))
===JOURNAL===
Dec 22 08:00:01 host my-app[2048]: Server listening on port 3000
===STDOUT_TAIL===
[INFO] Ready
===STDERR_TAIL===
`

	details, found := ParseProcessDetailsOutput(sample, 1, "prod-host", 2048)
	if !found {
		t.Fatalf("expected process to be found")
	}
	if details.Exe != "/usr/bin/node" || details.Cwd != "/srv/app" {
		t.Errorf("unexpected exe/cwd: %+v", details)
	}
	if details.SystemdUnit != "my-app.service" {
		t.Errorf("expected systemd unit my-app.service, got %q", details.SystemdUnit)
	}
	if details.Threads != 11 || details.OpenFDsCount != 2 || len(details.Sockets) != 1 {
		t.Errorf("unexpected threads/fds/sockets: %+v", details)
	}
	if details.StdoutTail != "[INFO] Ready" || details.JournalLogs == "" {
		t.Errorf("expected stdout tail and journal logs, got %+v", details)
	}

	_, foundMissing := ParseProcessDetailsOutput("===NOT_FOUND===\n", 1, "prod-host", 99999)
	if foundMissing {
		t.Errorf("expected NOT_FOUND probe to return found=false")
	}
}

func TestValidateProcessSignal(t *testing.T) {
	for _, valid := range []string{"SIGTERM", "sigkill", "SIGHUP", "SIGINT", "SIGSTOP", "SIGCONT"} {
		if _, err := ValidateProcessSignal(valid); err != nil {
			t.Errorf("expected valid signal %q, got %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "SIGUSR1", "9; rm -rf /", "KILL"} {
		if _, err := ValidateProcessSignal(invalid); err == nil {
			t.Errorf("expected invalid signal %q to fail", invalid)
		}
	}
}

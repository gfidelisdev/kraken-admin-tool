package host

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseCronProbeOutput(t *testing.T) {
	sample := `===CURRENT_USER===
ubuntu
===USER_CRONTAB===
# m h  dom mon dow   command
SHELL=/bin/bash
PATH=/usr/local/sbin:/usr/local/bin:/sbin:/bin:/usr/sbin:/usr/bin
0 3 * * * /usr/local/bin/backup.sh --full
@daily /home/ubuntu/cleanup.sh
# 0 4 * * * /disabled/job.sh
===SPOOL_CRONTABS===
---FILE:/var/spool/cron/crontabs/root---
*/15 * * * * /usr/sbin/logcheck
===ETC_CRONTAB===
SHELL=/bin/sh
17 *	* * *	root    cd / && run-parts --report /etc/cron.hourly
@reboot root /usr/local/bin/init-script.sh
===ETC_CRON_D===
---FILE:/etc/cron.d/certbot---
0 */12 * * * root test -x /usr/bin/certbot -a \! -d /run/systemd/system && certbot -q renew
===SYSTEMD_TIMERS===
Mon 2026-11-24 23:00:00 UTC  4h 45min left  Mon 2026-11-24 00:00:00 UTC  18h ago  logrotate.timer  logrotate.service
n/a                          -             n/a                          -        apt-daily.timer  apt-daily.service
`

	jobs, sources := ParseCronProbeOutput(sample)

	if len(jobs) != 8 {
		t.Fatalf("expected 8 parsed jobs, got %d: %+v", len(jobs), jobs)
	}

	if len(sources) != 4 {
		t.Fatalf("expected 4 sources, got %v", sources)
	}

	// Verify spool root job
	if jobs[0].Source != "user_crontab" || jobs[0].User != "root" || jobs[0].Schedule != "*/15 * * * *" || jobs[0].Command != "/usr/sbin/logcheck" {
		t.Errorf("unexpected job[0]: %+v", jobs[0])
	}

	// Verify current user crontab jobs
	if jobs[1].User != "ubuntu" || jobs[1].Schedule != "0 3 * * *" || jobs[1].Command != "/usr/local/bin/backup.sh --full" {
		t.Errorf("unexpected job[1]: %+v", jobs[1])
	}
	if jobs[2].Schedule != "@daily" || jobs[2].Command != "/home/ubuntu/cleanup.sh" {
		t.Errorf("unexpected job[2]: %+v", jobs[2])
	}

	// Verify /etc/crontab jobs (user field extracted)
	if jobs[3].Source != "system_crontab" || jobs[3].User != "root" || jobs[3].Schedule != "17 * * * *" {
		t.Errorf("unexpected job[3]: %+v", jobs[3])
	}
	if jobs[4].Source != "system_crontab" || jobs[4].Schedule != "@reboot" || jobs[4].User != "root" {
		t.Errorf("unexpected job[4]: %+v", jobs[4])
	}

	// Verify /etc/cron.d/certbot
	if jobs[5].Source != "cron_d" || jobs[5].SourceFile != "/etc/cron.d/certbot" || jobs[5].User != "root" {
		t.Errorf("unexpected job[5]: %+v", jobs[5])
	}

	// Verify systemd timer
	if jobs[6].Source != "systemd_timer" || jobs[6].SourceFile != "logrotate.timer" || jobs[6].Command != "logrotate.service" || jobs[6].Schedule != "in 4h 45min left" {
		t.Errorf("unexpected job[6]: %+v", jobs[6])
	}

	// Verify critical classification
	if !jobs[0].IsCritical {
		t.Errorf("expected root spool job to be flagged critical")
	}
	if !jobs[1].IsCritical {
		t.Errorf("expected backup.sh job to be flagged critical")
	}
	if jobs[2].IsCritical {
		t.Errorf("expected ubuntu cleanup.sh not to be critical, got reason: %s", jobs[2].CriticalReason)
	}
	if !jobs[3].IsCritical || !jobs[5].IsCritical {
		t.Errorf("expected system_crontab and cron_d jobs to be critical")
	}
}

func TestCronValidationHelpers(t *testing.T) {
	validSchedules := []string{"0 2 * * *", "*/15 * * * *", "@daily", "@reboot"}
	for _, s := range validSchedules {
		if err := ValidateCronSchedule(s); err != nil {
			t.Errorf("expected valid schedule %q, got error: %v", s, err)
		}
	}

	invalidSchedules := []string{"", "* * *", "0 2 * * *\n* * * * *", "@bogus", "0;rm -rf / * * *"}
	for _, s := range invalidSchedules {
		if err := ValidateCronSchedule(s); err == nil {
			t.Errorf("expected invalid schedule %q to fail", s)
		}
	}

	if err := ValidateLinuxUsername("root"); err != nil {
		t.Errorf("expected valid username root, got %v", err)
	}
	if err := ValidateLinuxUsername("root;whoami"); err == nil {
		t.Errorf("expected invalid username to fail")
	}

	if err := ValidateCronDFilename("certbot-renew"); err != nil {
		t.Errorf("expected valid cron.d filename, got %v", err)
	}
	if err := ValidateCronDFilename("../passwd"); err == nil {
		t.Errorf("expected path traversal cron.d filename to fail")
	}
}

func TestCronUpdateAwkReplacement(t *testing.T) {
	tmpDir := t.TempDir()
	cronFile := filepath.Join(tmpDir, "test_crontab")

	oldLine := `0 */12 * * * root test -x /usr/bin/certbot -a \! -d /run/systemd/system && certbot -q renew`
	newLine := `30 */6 * * * root test -x /usr/bin/certbot -a \! -d /run/systemd/system && certbot -q renew`
	initialContent := "SHELL=/bin/sh\n" + oldLine + "\n@daily root /usr/local/bin/other.sh\n"

	if err := os.WriteFile(cronFile, []byte(initialContent), 0644); err != nil {
		t.Fatalf("failed to write temp cron file: %v", err)
	}

	oldB64 := base64.StdEncoding.EncodeToString([]byte(oldLine))
	newB64 := base64.StdEncoding.EncodeToString([]byte(newLine))
	shellCmd := fmt.Sprintf(
		`OLD=$(printf "%%s" %q | base64 -d); NEW=$(printf "%%s" %q | base64 -d); export OLD NEW; TMP=$(mktemp) && awk "!r && \$0==ENVIRON[\"OLD\"] {print ENVIRON[\"NEW\"]; r=1; next} {print} END {if (!r) exit 42}" %s > "$TMP" && chmod 0644 "$TMP" && mv "$TMP" %s; RC=$?; rm -f "$TMP"; exit $RC`,
		oldB64, newB64, cronFile, cronFile,
	)

	cmd := exec.Command("sh", "-c", shellCmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("expected awk replacement to succeed, got err=%v out=%s", err, string(out))
	}

	updatedBytes, err := os.ReadFile(cronFile)
	if err != nil {
		t.Fatalf("failed to read updated cron file: %v", err)
	}
	updated := string(updatedBytes)
	if !strings.Contains(updated, newLine) || strings.Contains(updated, oldLine) {
		t.Fatalf("unexpected updated content:\n%s", updated)
	}
	if !strings.Contains(updated, "@daily root /usr/local/bin/other.sh") {
		t.Fatalf("other cron lines should be preserved, got:\n%s", updated)
	}

	// Re-running with oldLine should exit 42 and not modify the file
	cmd2 := exec.Command("sh", "-c", shellCmd)
	err = cmd2.Run()
	if err == nil {
		t.Fatalf("expected exit 42 when old line is missing, got nil")
	}
	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 42 {
		t.Fatalf("expected exit code 42, got %v", err)
	}
}

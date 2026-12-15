package host

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/kraken/admin-tool/backend/internal/audit"
	"github.com/kraken/admin-tool/backend/internal/auth"
	"github.com/kraken/admin-tool/backend/internal/models"
)

// HostCronjob represents an active/enabled scheduled job on a host.
type HostCronjob struct {
	ID             string `json:"id"`
	Source         string `json:"source"` // "user_crontab" | "system_crontab" | "cron_d" | "systemd_timer"
	SourceFile     string `json:"source_file"`
	User           string `json:"user"`
	Schedule       string `json:"schedule"`
	Command        string `json:"command"`
	RawLine        string `json:"raw_line,omitempty"`
	Description    string `json:"description,omitempty"`
	NextRun        string `json:"next_run,omitempty"`
	LastRun        string `json:"last_run,omitempty"`
	Enabled        bool   `json:"enabled"`
	IsCritical     bool   `json:"is_critical"`
	CriticalReason string `json:"critical_reason,omitempty"`
}

// HostCronjobsResponse is returned by GET /api/hosts/{id}/cronjobs.
type HostCronjobsResponse struct {
	ServerID    uint          `json:"server_id"`
	ServerName  string        `json:"server_name"`
	Cronjobs    []HostCronjob `json:"cronjobs"`
	Sources     []string      `json:"sources"`
	Warnings    []string      `json:"warnings,omitempty"`
	CollectedAt time.Time     `json:"collected_at"`
}

// CreateCronjobRequest is the payload for POST /api/hosts/{id}/cronjobs.
type CreateCronjobRequest struct {
	Source       string `json:"source"`                 // "user_crontab" | "system_crontab" | "cron_d"
	CronDFile    string `json:"cron_d_file,omitempty"`  // filename under /etc/cron.d/ when source == "cron_d"
	User         string `json:"user,omitempty"`         // target user (required for system_crontab/cron_d; optional for user_crontab)
	Schedule     string `json:"schedule"`               // 5-field cron expression or @special
	Command      string `json:"command"`                // command to execute
	SudoPassword string `json:"sudo_password,omitempty"`
}

// DeleteCronjobRequest is the payload for DELETE /api/hosts/{id}/cronjobs.
type DeleteCronjobRequest struct {
	Source       string `json:"source"` // "user_crontab" | "system_crontab" | "cron_d"
	SourceFile   string `json:"source_file"`
	User         string `json:"user,omitempty"`
	RawLine      string `json:"raw_line"`
	SudoPassword string `json:"sudo_password,omitempty"`
}

// UpdateCronjobRequest is the payload for PUT /api/hosts/{id}/cronjobs.
type UpdateCronjobRequest struct {
	Source       string `json:"source"` // "user_crontab" | "system_crontab" | "cron_d"
	SourceFile   string `json:"source_file"`
	User         string `json:"user,omitempty"`
	OldRawLine   string `json:"old_raw_line"`
	Schedule     string `json:"schedule"`
	Command      string `json:"command"`
	SudoPassword string `json:"sudo_password,omitempty"`
}

const cronProbeCommand = `sh -c '
PATH="$PATH:/usr/bin:/bin:/usr/sbin:/sbin:/usr/local/bin:/usr/local/sbin"
echo "===CURRENT_USER==="
whoami 2>/dev/null || id -un 2>/dev/null || echo "unknown"
echo "===USER_CRONTAB==="
crontab -l 2>/dev/null || true
echo "===SPOOL_CRONTABS==="
for dir in /var/spool/cron/crontabs /var/spool/cron; do
  if [ -d "$dir" ] && [ -r "$dir" ]; then
    for f in "$dir"/*; do
      [ -f "$f" ] && [ -r "$f" ] || continue
      echo "---FILE:$f---"
      cat "$f" 2>/dev/null || true
    done
  fi
done
echo "===ETC_CRONTAB==="
if [ -r /etc/crontab ]; then
  cat /etc/crontab 2>/dev/null || true
fi
echo "===ETC_CRON_D==="
if [ -d /etc/cron.d ] && [ -r /etc/cron.d ]; then
  for f in /etc/cron.d/*; do
    [ -f "$f" ] && [ -r "$f" ] || continue
    echo "---FILE:$f---"
    cat "$f" 2>/dev/null || true
  done
fi
echo "===SYSTEMD_TIMERS==="
if command -v systemctl >/dev/null 2>&1; then
  systemctl list-timers --no-pager --no-legend 2>/dev/null || true
fi
'`

var (
	envAssignRegex    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	linuxUserRegex    = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}\$?$`)
	cronDFileRegex    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
	cronFieldRegex    = regexp.MustCompile(`^[0-9*,/\-A-Za-z]+$`)
	timerSplitRegex   = regexp.MustCompile(`\s{2,}`)
	allowedCronMacros = map[string]bool{
		"@reboot":   true,
		"@yearly":   true,
		"@annually": true,
		"@monthly":  true,
		"@weekly":   true,
		"@daily":    true,
		"@midnight": true,
		"@hourly":   true,
	}
)

// ValidateCronSchedule checks that schedule is a valid 5-field cron expression or @macro.
func ValidateCronSchedule(schedule string) error {
	s := strings.TrimSpace(schedule)
	if s == "" {
		return errors.New("schedule cannot be empty")
	}
	if strings.ContainsAny(s, "\r\n\x00") {
		return errors.New("schedule contains invalid control characters")
	}
	if strings.HasPrefix(s, "@") {
		if !allowedCronMacros[strings.ToLower(s)] {
			return fmt.Errorf("unsupported cron macro '%s'", s)
		}
		return nil
	}
	fields := strings.Fields(s)
	if len(fields) != 5 {
		return fmt.Errorf("cron schedule must have 5 fields (minute hour dom month dow), got %d", len(fields))
	}
	for _, f := range fields {
		if !cronFieldRegex.MatchString(f) {
			return fmt.Errorf("invalid cron schedule field '%s'", f)
		}
	}
	return nil
}

// ValidateLinuxUsername ensures a safe Linux username without shell metacharacters.
func ValidateLinuxUsername(user string) error {
	u := strings.TrimSpace(user)
	if u == "" {
		return errors.New("username cannot be empty")
	}
	if !linuxUserRegex.MatchString(u) {
		return fmt.Errorf("invalid Linux username '%s'", user)
	}
	return nil
}

// ValidateCronDFilename ensures a safe filename under /etc/cron.d/ without path traversal.
func ValidateCronDFilename(name string) error {
	n := strings.TrimSpace(name)
	if n == "" || n == "." || n == ".." || strings.Contains(n, "..") {
		return errors.New("invalid /etc/cron.d filename")
	}
	if !cronDFileRegex.MatchString(n) {
		return fmt.Errorf("invalid /etc/cron.d filename '%s': use alphanumeric, '.', '-', or '_'", name)
	}
	return nil
}

func classifyCriticalCronjob(job *HostCronjob) {
	var reasons []string

	if job.Source == "system_crontab" {
		reasons = append(reasons, "system-wide /etc/crontab entry")
	} else if job.Source == "cron_d" {
		reasons = append(reasons, "system-wide /etc/cron.d entry")
	} else if job.Source == "systemd_timer" {
		reasons = append(reasons, "managed systemd timer")
	}

	if strings.EqualFold(strings.TrimSpace(job.User), "root") {
		reasons = append(reasons, "runs with root privileges")
	}

	lowerCmd := strings.ToLower(job.Command)
	criticalKeywords := []struct {
		kw     string
		reason string
	}{
		{"certbot", "TLS certificate renewal"},
		{"logrotate", "system log rotation"},
		{"run-parts", "system periodic directory runner"},
		{"backup", "backup routine"},
		{"pg_dump", "PostgreSQL backup"},
		{"mysqldump", "MySQL backup"},
		{"apt", "system package maintenance"},
		{"dnf", "system package maintenance"},
		{"yum", "system package maintenance"},
		{"reboot", "system reboot/power"},
		{"shutdown", "system shutdown"},
		{"systemctl", "systemd service control"},
		{"rm -rf", "destructive file deletion"},
	}

	for _, item := range criticalKeywords {
		if strings.Contains(lowerCmd, item.kw) {
			reasons = append(reasons, item.reason)
			break
		}
	}

	if len(reasons) > 0 {
		job.IsCritical = true
		job.CriticalReason = strings.Join(reasons, "; ")
	}
}

// ListCronjobsHandler probes a host for enabled cronjobs and active systemd timers.
func (h *Handler) ListCronjobsHandler(w http.ResponseWriter, r *http.Request) {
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

	stdout, stderr, exitCode, execErr := h.runCronCmd(ctx, r, server, exec, cronProbeCommand, "")
	if execErr != nil && strings.TrimSpace(stdout) == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": fmt.Sprintf("Failed to query cronjobs (exit %d): %v %s", exitCode, execErr, strings.TrimSpace(stderr)),
		})
		return
	}

	jobs, sources := ParseCronProbeOutput(stdout)
	resp := HostCronjobsResponse{
		ServerID:    server.ID,
		ServerName:  server.Name,
		Cronjobs:    jobs,
		Sources:     sources,
		CollectedAt: time.Now().UTC(),
	}
	if strings.TrimSpace(stderr) != "" {
		resp.Warnings = append(resp.Warnings, strings.TrimSpace(stderr))
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// CreateCronjobHandler adds a new cronjob entry to a user crontab, /etc/crontab, or /etc/cron.d/.
func (h *Handler) CreateCronjobHandler(w http.ResponseWriter, r *http.Request) {
	idParam := chi.URLParam(r, "id")
	id, err := strconv.ParseUint(idParam, 10, 32)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid server ID"})
		return
	}

	var req CreateCronjobRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid request payload"})
		return
	}

	if err := ValidateCronSchedule(req.Schedule); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}

	cmdStr := strings.TrimSpace(req.Command)
	if cmdStr == "" || strings.ContainsAny(cmdStr, "\r\n\x00") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Command cannot be empty or contain newlines"})
		return
	}

	var cronLine string
	var shellCmd string
	targetDesc := req.Source

	switch req.Source {
	case "user_crontab":
		if strings.TrimSpace(req.User) != "" {
			if err := ValidateLinuxUsername(req.User); err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
		}
		cronLine = fmt.Sprintf("%s %s", strings.TrimSpace(req.Schedule), cmdStr)
		b64 := base64.StdEncoding.EncodeToString([]byte(cronLine))
		targetUser := strings.TrimSpace(req.User)
		if targetUser != "" {
			targetDesc = "crontab:" + targetUser
			shellCmd = fmt.Sprintf(
				`sh -c 'LINE=$(printf "%%s" %q | base64 -d); (crontab -u %s -l 2>/dev/null || true; printf "%%s\n" "$LINE") | crontab -u %s -'`,
				b64, targetUser, targetUser,
			)
		} else {
			shellCmd = fmt.Sprintf(
				`sh -c 'LINE=$(printf "%%s" %q | base64 -d); (crontab -l 2>/dev/null || true; printf "%%s\n" "$LINE") | crontab -'`,
				b64,
			)
		}

	case "system_crontab":
		if err := ValidateLinuxUsername(req.User); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		cronLine = fmt.Sprintf("%s %s %s", strings.TrimSpace(req.Schedule), strings.TrimSpace(req.User), cmdStr)
		b64 := base64.StdEncoding.EncodeToString([]byte(cronLine))
		targetDesc = "/etc/crontab"
		shellCmd = fmt.Sprintf(
			`sh -c 'LINE=$(printf "%%s" %q | base64 -d); printf "%%s\n" "$LINE" >> /etc/crontab'`,
			b64,
		)

	case "cron_d":
		if err := ValidateLinuxUsername(req.User); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		if err := ValidateCronDFilename(req.CronDFile); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		filePath := "/etc/cron.d/" + strings.TrimSpace(req.CronDFile)
		cronLine = fmt.Sprintf("%s %s %s", strings.TrimSpace(req.Schedule), strings.TrimSpace(req.User), cmdStr)
		b64 := base64.StdEncoding.EncodeToString([]byte(cronLine))
		targetDesc = filePath
		shellCmd = fmt.Sprintf(
			`sh -c 'LINE=$(printf "%%s" %q | base64 -d); if [ ! -f %s ]; then printf "SHELL=/bin/sh\nPATH=/usr/local/sbin:/usr/local/bin:/sbin:/bin:/usr/sbin:/usr/bin\n" > %s; chmod 0644 %s; fi; printf "%%s\n" "$LINE" >> %s'`,
			b64, filePath, filePath, filePath, filePath,
		)

	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Unsupported cronjob source: " + req.Source})
		return
	}

	server, exec, err := h.resolveServerAndExecutor(r, uint(id))
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Failed to connect to host: " + err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	stdout, stderr, exitCode, execErr := h.runCronCmd(ctx, r, server, exec, shellCmd, req.SudoPassword)

	username, userID := "system", uint(0)
	if u := auth.GetUserFromContext(r.Context()); u != nil {
		username, userID = u.Username, u.UserID
	}

	if execErr != nil || exitCode != 0 {
		errMsg := strings.TrimSpace(stderr)
		if errMsg == "" {
			errMsg = strings.TrimSpace(stdout)
		}
		if errMsg == "" && execErr != nil {
			errMsg = execErr.Error()
		}
		audit.Log(h.DB, userID, username, "CRONJOB_CREATE", "docker_server", fmt.Sprintf("%s (%s)", server.Name, targetDesc), cronLine+" -> "+errMsg, "FAILED")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf("Failed to create cronjob (exit %d): %s", exitCode, errMsg)})
		return
	}

	audit.Log(h.DB, userID, username, "CRONJOB_CREATE", "docker_server", fmt.Sprintf("%s (%s)", server.Name, targetDesc), cronLine, "SUCCESS")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"message": "Cronjob created successfully",
		"target":  targetDesc,
		"line":    cronLine,
	})
}

// DeleteCronjobHandler removes a specific cronjob line from a user crontab, /etc/crontab, or /etc/cron.d/.
func (h *Handler) DeleteCronjobHandler(w http.ResponseWriter, r *http.Request) {
	idParam := chi.URLParam(r, "id")
	id, err := strconv.ParseUint(idParam, 10, 32)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid server ID"})
		return
	}

	var req DeleteCronjobRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid request payload"})
		return
	}

	rawLine := strings.TrimSpace(req.RawLine)
	if rawLine == "" || strings.ContainsAny(rawLine, "\r\n\x00") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid raw_line parameter"})
		return
	}

	b64 := base64.StdEncoding.EncodeToString([]byte(rawLine))
	var shellCmd string
	targetDesc := req.SourceFile

	switch req.Source {
	case "user_crontab":
		targetUser := strings.TrimSpace(req.User)
		if targetUser != "" {
			if err := ValidateLinuxUsername(targetUser); err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			shellCmd = fmt.Sprintf(
				`sh -c 'TARGET=$(printf "%%s" %q | base64 -d); crontab -u %s -l 2>/dev/null | awk -v t="$TARGET" "!d && \$0==t {d=1; next} {print}" | crontab -u %s -'`,
				b64, targetUser, targetUser,
			)
		} else {
			shellCmd = fmt.Sprintf(
				`sh -c 'TARGET=$(printf "%%s" %q | base64 -d); crontab -l 2>/dev/null | awk -v t="$TARGET" "!d && \$0==t {d=1; next} {print}" | crontab -'`,
				b64,
			)
		}

	case "system_crontab":
		targetDesc = "/etc/crontab"
		shellCmd = fmt.Sprintf(
			`sh -c 'TARGET=$(printf "%%s" %q | base64 -d); TMP=$(mktemp) && awk -v t="$TARGET" "!d && \$0==t {d=1; next} {print}" /etc/crontab > "$TMP" && chmod 0644 "$TMP" && mv "$TMP" /etc/crontab'`,
			b64,
		)

	case "cron_d":
		fileName := strings.TrimPrefix(strings.TrimSpace(req.SourceFile), "/etc/cron.d/")
		if err := ValidateCronDFilename(fileName); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		filePath := "/etc/cron.d/" + fileName
		targetDesc = filePath
		shellCmd = fmt.Sprintf(
			`sh -c 'TARGET=$(printf "%%s" %q | base64 -d); TMP=$(mktemp) && awk -v t="$TARGET" "!d && \$0==t {d=1; next} {print}" %s > "$TMP" && chmod 0644 "$TMP" && mv "$TMP" %s'`,
			b64, filePath, filePath,
		)

	case "systemd_timer":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Systemd timers are read-only and cannot be deleted as crontab entries"})
		return

	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Unsupported cronjob source: " + req.Source})
		return
	}

	server, exec, err := h.resolveServerAndExecutor(r, uint(id))
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Failed to connect to host: " + err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	stdout, stderr, exitCode, execErr := h.runCronCmd(ctx, r, server, exec, shellCmd, req.SudoPassword)

	username, userID := "system", uint(0)
	if u := auth.GetUserFromContext(r.Context()); u != nil {
		username, userID = u.Username, u.UserID
	}

	if execErr != nil || exitCode != 0 {
		errMsg := strings.TrimSpace(stderr)
		if errMsg == "" {
			errMsg = strings.TrimSpace(stdout)
		}
		if errMsg == "" && execErr != nil {
			errMsg = execErr.Error()
		}
		audit.Log(h.DB, userID, username, "CRONJOB_DELETE", "docker_server", fmt.Sprintf("%s (%s)", server.Name, targetDesc), rawLine+" -> "+errMsg, "FAILED")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf("Failed to delete cronjob (exit %d): %s", exitCode, errMsg)})
		return
	}

	audit.Log(h.DB, userID, username, "CRONJOB_DELETE", "docker_server", fmt.Sprintf("%s (%s)", server.Name, targetDesc), rawLine, "SUCCESS")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"message": "Cronjob removed successfully",
		"target":  targetDesc,
	})
}

// UpdateCronjobHandler replaces an existing cronjob line in a user crontab, /etc/crontab, or /etc/cron.d/.
func (h *Handler) UpdateCronjobHandler(w http.ResponseWriter, r *http.Request) {
	idParam := chi.URLParam(r, "id")
	id, err := strconv.ParseUint(idParam, 10, 32)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid server ID"})
		return
	}

	var req UpdateCronjobRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid request payload"})
		return
	}

	if strings.TrimSpace(req.OldRawLine) == "" || strings.ContainsAny(req.OldRawLine, "\r\n\x00") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid old_raw_line parameter"})
		return
	}

	if err := ValidateCronSchedule(req.Schedule); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}

	cmdStr := strings.TrimSpace(req.Command)
	if cmdStr == "" || strings.ContainsAny(cmdStr, "\r\n\x00") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Command cannot be empty or contain newlines"})
		return
	}

	oldB64 := base64.StdEncoding.EncodeToString([]byte(req.OldRawLine))
	var newLine string
	var shellCmd string
	targetDesc := req.SourceFile

	switch req.Source {
	case "user_crontab":
		targetUser := strings.TrimSpace(req.User)
		if targetUser != "" {
			if err := ValidateLinuxUsername(targetUser); err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
		}
		newLine = fmt.Sprintf("%s %s", strings.TrimSpace(req.Schedule), cmdStr)
		newB64 := base64.StdEncoding.EncodeToString([]byte(newLine))
		if targetUser != "" {
			targetDesc = "crontab:" + targetUser
			shellCmd = fmt.Sprintf(
				`sh -c 'OLD=$(printf "%%s" %q | base64 -d); NEW=$(printf "%%s" %q | base64 -d); export OLD NEW; TMP=$(mktemp) && (crontab -u %s -l 2>/dev/null || true) | awk "!r && \$0==ENVIRON[\"OLD\"] {print ENVIRON[\"NEW\"]; r=1; next} {print} END {if (!r) exit 42}" > "$TMP" && crontab -u %s "$TMP"; RC=$?; rm -f "$TMP"; exit $RC'`,
				oldB64, newB64, targetUser, targetUser,
			)
		} else {
			shellCmd = fmt.Sprintf(
				`sh -c 'OLD=$(printf "%%s" %q | base64 -d); NEW=$(printf "%%s" %q | base64 -d); export OLD NEW; TMP=$(mktemp) && (crontab -l 2>/dev/null || true) | awk "!r && \$0==ENVIRON[\"OLD\"] {print ENVIRON[\"NEW\"]; r=1; next} {print} END {if (!r) exit 42}" > "$TMP" && crontab "$TMP"; RC=$?; rm -f "$TMP"; exit $RC'`,
				oldB64, newB64,
			)
		}

	case "system_crontab":
		if err := ValidateLinuxUsername(req.User); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		newLine = fmt.Sprintf("%s %s %s", strings.TrimSpace(req.Schedule), strings.TrimSpace(req.User), cmdStr)
		newB64 := base64.StdEncoding.EncodeToString([]byte(newLine))
		targetDesc = "/etc/crontab"
		shellCmd = fmt.Sprintf(
			`sh -c 'OLD=$(printf "%%s" %q | base64 -d); NEW=$(printf "%%s" %q | base64 -d); export OLD NEW; TMP=$(mktemp) && awk "!r && \$0==ENVIRON[\"OLD\"] {print ENVIRON[\"NEW\"]; r=1; next} {print} END {if (!r) exit 42}" /etc/crontab > "$TMP" && chmod 0644 "$TMP" && mv "$TMP" /etc/crontab; RC=$?; rm -f "$TMP"; exit $RC'`,
			oldB64, newB64,
		)

	case "cron_d":
		if err := ValidateLinuxUsername(req.User); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		fileName := strings.TrimPrefix(strings.TrimSpace(req.SourceFile), "/etc/cron.d/")
		if err := ValidateCronDFilename(fileName); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		filePath := "/etc/cron.d/" + fileName
		newLine = fmt.Sprintf("%s %s %s", strings.TrimSpace(req.Schedule), strings.TrimSpace(req.User), cmdStr)
		newB64 := base64.StdEncoding.EncodeToString([]byte(newLine))
		targetDesc = filePath
		shellCmd = fmt.Sprintf(
			`sh -c 'OLD=$(printf "%%s" %q | base64 -d); NEW=$(printf "%%s" %q | base64 -d); export OLD NEW; TMP=$(mktemp) && awk "!r && \$0==ENVIRON[\"OLD\"] {print ENVIRON[\"NEW\"]; r=1; next} {print} END {if (!r) exit 42}" %s > "$TMP" && chmod 0644 "$TMP" && mv "$TMP" %s; RC=$?; rm -f "$TMP"; exit $RC'`,
			oldB64, newB64, filePath, filePath,
		)

	case "systemd_timer":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Systemd timers are read-only and cannot be edited as crontab entries"})
		return

	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Unsupported cronjob source: " + req.Source})
		return
	}

	server, exec, err := h.resolveServerAndExecutor(r, uint(id))
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Failed to connect to host: " + err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	stdout, stderr, exitCode, execErr := h.runCronCmd(ctx, r, server, exec, shellCmd, req.SudoPassword)

	username, userID := "system", uint(0)
	if u := auth.GetUserFromContext(r.Context()); u != nil {
		username, userID = u.Username, u.UserID
	}

	if execErr != nil || exitCode != 0 {
		errMsg := strings.TrimSpace(stderr)
		if exitCode == 42 {
			errMsg = "Original cronjob line was not found; please refresh and try again"
		}
		if errMsg == "" {
			errMsg = strings.TrimSpace(stdout)
		}
		if errMsg == "" && execErr != nil {
			errMsg = execErr.Error()
		}
		audit.Log(h.DB, userID, username, "CRONJOB_UPDATE", "docker_server", fmt.Sprintf("%s (%s)", server.Name, targetDesc), req.OldRawLine+" => "+newLine+" -> "+errMsg, "FAILED")
		w.Header().Set("Content-Type", "application/json")
		if exitCode == 42 {
			w.WriteHeader(http.StatusConflict)
		} else {
			w.WriteHeader(http.StatusBadRequest)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf("Failed to update cronjob (exit %d): %s", exitCode, errMsg)})
		return
	}

	audit.Log(h.DB, userID, username, "CRONJOB_UPDATE", "docker_server", fmt.Sprintf("%s (%s)", server.Name, targetDesc), req.OldRawLine+" => "+newLine, "SUCCESS")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"message": "Cronjob updated successfully",
		"target":  targetDesc,
		"line":    newLine,
	})
}

func (h *Handler) runCronCmd(ctx context.Context, r *http.Request, server *models.DockerServer, exec Executor, cmd, bodySudo string) (string, string, int, error) {
	sudoPassword := strings.TrimSpace(bodySudo)
	if sudoPassword == "" {
		sudoPassword = r.Header.Get("X-Sudo-Password")
	}

	isPluginManaged := server.CredentialSource == models.CredentialSourcePlugin ||
		server.CredentialSource == models.CredentialSourceVault ||
		strings.TrimSpace(server.SecretReference) != ""

	if sudoPassword == "" && h.DockerService != nil && (server.SudoPolicy != "always_prompt" || isPluginManaged) {
		if resolved, resErr := h.DockerService.ResolveServerCredentials(ctx, server, "sudo_exec"); resErr == nil {
			if resolved.SudoPassword != "" {
				sudoPassword = resolved.SudoPassword
			} else if resolved.SSHPassword != "" {
				sudoPassword = resolved.SSHPassword
			}
		}
	}

	if sudoPassword != "" {
		stdout, stderr, code, err := exec.ExecuteSudo(ctx, cmd, sudoPassword)
		if err == nil && code == 0 {
			return stdout, stderr, code, nil
		}
	}

	return exec.Execute(ctx, cmd)
}

// ParseCronProbeOutput parses the delimited sections produced by cronProbeCommand.
func ParseCronProbeOutput(output string) ([]HostCronjob, []string) {
	sections := splitProbeSections(output)
	currentUser := strings.TrimSpace(sections["CURRENT_USER"])
	if currentUser == "" {
		currentUser = "current"
	}

	jobs := make([]HostCronjob, 0)
	sourceSet := make(map[string]bool)
	seenSpoolUsers := make(map[string]bool)

	addJob := func(job HostCronjob) {
		job.ID = fmt.Sprintf("%s:%d", job.Source, len(jobs)+1)
		classifyCriticalCronjob(&job)
		jobs = append(jobs, job)
		sourceSet[job.Source] = true
	}

	// 1. Spool crontabs (/var/spool/cron/crontabs/<user> or /var/spool/cron/<user>)
	if spoolRaw, ok := sections["SPOOL_CRONTABS"]; ok && strings.TrimSpace(spoolRaw) != "" {
		for filePath, content := range splitFileBlocks(spoolRaw) {
			parts := strings.Split(strings.TrimRight(filePath, "/"), "/")
			user := parts[len(parts)-1]
			seenSpoolUsers[user] = true
			for _, j := range parseCrontabLines(content, "user_crontab", filePath, user, false) {
				addJob(j)
			}
		}
	}

	// 2. Current user's crontab -l (avoid duplicating if already read from spool)
	if userRaw, ok := sections["USER_CRONTAB"]; ok && strings.TrimSpace(userRaw) != "" && !seenSpoolUsers[currentUser] {
		sourceFile := fmt.Sprintf("crontab -l (%s)", currentUser)
		for _, j := range parseCrontabLines(userRaw, "user_crontab", sourceFile, currentUser, false) {
			addJob(j)
		}
	}

	// 3. /etc/crontab (system-wide, includes user column)
	if etcRaw, ok := sections["ETC_CRONTAB"]; ok && strings.TrimSpace(etcRaw) != "" {
		for _, j := range parseCrontabLines(etcRaw, "system_crontab", "/etc/crontab", "", true) {
			addJob(j)
		}
	}

	// 4. /etc/cron.d/* (system-wide, includes user column)
	if cronDRaw, ok := sections["ETC_CRON_D"]; ok && strings.TrimSpace(cronDRaw) != "" {
		for filePath, content := range splitFileBlocks(cronDRaw) {
			for _, j := range parseCrontabLines(content, "cron_d", filePath, "", true) {
				addJob(j)
			}
		}
	}

	// 5. systemd timers
	if timersRaw, ok := sections["SYSTEMD_TIMERS"]; ok && strings.TrimSpace(timersRaw) != "" {
		for _, j := range parseSystemdTimers(timersRaw) {
			addJob(j)
		}
	}

	sources := make([]string, 0, len(sourceSet))
	for _, s := range []string{"user_crontab", "system_crontab", "cron_d", "systemd_timer"} {
		if sourceSet[s] {
			sources = append(sources, s)
		}
	}

	return jobs, sources
}

func splitProbeSections(output string) map[string]string {
	sections := make(map[string]string)
	var currentKey string
	var buf strings.Builder

	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "===") && strings.HasSuffix(line, "===") && len(line) > 6 {
			if currentKey != "" {
				sections[currentKey] = buf.String()
				buf.Reset()
			}
			currentKey = strings.TrimSuffix(strings.TrimPrefix(line, "==="), "===")
			continue
		}
		if currentKey != "" {
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
	}
	if currentKey != "" {
		sections[currentKey] = buf.String()
	}
	return sections
}

func splitFileBlocks(raw string) map[string]string {
	files := make(map[string]string)
	var currentFile string
	var buf strings.Builder

	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "---FILE:") && strings.HasSuffix(line, "---") {
			if currentFile != "" {
				files[currentFile] = buf.String()
				buf.Reset()
			}
			currentFile = strings.TrimSuffix(strings.TrimPrefix(line, "---FILE:"), "---")
			continue
		}
		if currentFile != "" {
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
	}
	if currentFile != "" {
		files[currentFile] = buf.String()
	}
	return files
}

func parseCrontabLines(content, source, sourceFile, defaultUser string, hasUserField bool) []HostCronjob {
	var jobs []HostCronjob
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		rawLine := scanner.Text()
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || envAssignRegex.MatchString(line) {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}

		var schedule, user, command string
		if strings.HasPrefix(fields[0], "@") {
			schedule = fields[0]
			if hasUserField {
				if len(fields) < 3 {
					continue
				}
				user = fields[1]
				command = strings.Join(fields[2:], " ")
			} else {
				user = defaultUser
				command = strings.Join(fields[1:], " ")
			}
		} else {
			minFields := 6
			if hasUserField {
				minFields = 7
			}
			if len(fields) < minFields {
				continue
			}
			schedule = strings.Join(fields[:5], " ")
			if hasUserField {
				user = fields[5]
				command = strings.Join(fields[6:], " ")
			} else {
				user = defaultUser
				command = strings.Join(fields[5:], " ")
			}
		}

		if strings.TrimSpace(command) == "" {
			continue
		}

		jobs = append(jobs, HostCronjob{
			Source:     source,
			SourceFile: sourceFile,
			User:       user,
			Schedule:   schedule,
			Command:    command,
			RawLine:    rawLine,
			Enabled:    true,
		})
	}
	return jobs
}

func parseSystemdTimers(raw string) []HostCronjob {
	var jobs []HostCronjob
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "NEXT ") {
			continue
		}

		cols := timerSplitRegex.Split(line, -1)
		if len(cols) < 6 {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			unit := fields[len(fields)-2]
			activates := fields[len(fields)-1]
			if !strings.HasSuffix(unit, ".timer") {
				continue
			}
			jobs = append(jobs, HostCronjob{
				Source:     "systemd_timer",
				SourceFile: unit,
				User:       "systemd",
				Schedule:   "systemd-timer",
				Command:    activates,
				Enabled:    true,
			})
			continue
		}

		nextRun := strings.TrimSpace(cols[0])
		left := strings.TrimSpace(cols[1])
		lastRun := strings.TrimSpace(cols[2])
		unit := strings.TrimSpace(cols[len(cols)-2])
		activates := strings.TrimSpace(cols[len(cols)-1])

		if !strings.HasSuffix(unit, ".timer") {
			continue
		}

		schedule := "systemd-timer"
		if left != "" && left != "-" && left != "n/a" {
			schedule = "in " + left
		}

		jobs = append(jobs, HostCronjob{
			Source:     "systemd_timer",
			SourceFile: unit,
			User:       "systemd",
			Schedule:   schedule,
			Command:    activates,
			NextRun:    nextRun,
			LastRun:    lastRun,
			Enabled:    true,
		})
	}
	return jobs
}

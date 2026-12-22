package host

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/kraken/admin-tool/backend/internal/auth"
	"github.com/kraken/admin-tool/backend/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupTestRouter(t *testing.T, db *gorm.DB, jwtSecret string) (*chi.Mux, *Handler) {
	r := chi.NewRouter()
	handler := NewHandler(db, nil)

	r.Group(func(protected chi.Router) {
		protected.Use(auth.AuthMiddleware(jwtSecret))

		// Read-only active jobs & cronjobs
		protected.Get("/api/hosts/packages/upgrade/active", handler.ListActiveUpgradeJobsHandler)
		protected.Get("/api/hosts/{id}/packages/upgrade/active", handler.GetActiveUpgradeJobHandler)
		protected.Get("/api/hosts/{id}/cronjobs", handler.ListCronjobsHandler)
		protected.Get("/api/hosts/{id}/processes", handler.ListProcessesHandler)

		// Package operations: admin and operator
		protected.Group(func(opRouter chi.Router) {
			opRouter.Use(auth.RequireRoles("admin", "operator"))
			opRouter.Post("/api/hosts/{id}/packages/check", handler.CheckPackagesHandler)
			opRouter.Post("/api/hosts/{id}/packages/upgrade", handler.UpgradePackagesHandler)
			opRouter.Post("/api/hosts/{id}/packages/upgrade/stream", handler.UpgradePackagesStreamHandler)
			opRouter.Get("/api/hosts/{id}/packages/upgrade/stream", handler.UpgradePackagesStreamHandler)
			opRouter.Put("/api/hosts/{id}/package-manager", handler.UpdatePackageManagerHandler)
			opRouter.Post("/api/hosts/{id}/cronjobs", handler.CreateCronjobHandler)
			opRouter.Put("/api/hosts/{id}/cronjobs", handler.UpdateCronjobHandler)
			opRouter.Delete("/api/hosts/{id}/cronjobs", handler.DeleteCronjobHandler)
			opRouter.Get("/api/hosts/{id}/processes/{pid}/details", handler.GetProcessDetailsHandler)
			opRouter.Post("/api/hosts/{id}/processes/{pid}/signal", handler.SignalProcessHandler)
		})

		// Sudo policy & password clearing: admin only
		protected.Group(func(adminRouter chi.Router) {
			adminRouter.Use(auth.RequireRole("admin"))
			adminRouter.Post("/api/hosts/{id}/sudo-policy", handler.UpdateSudoPolicyHandler)
			adminRouter.Delete("/api/hosts/{id}/sudo-password", handler.ClearSudoPasswordHandler)
		})
	})

	return r, handler
}

func TestAuthorizationBypass_PrivilegeEscalationDefense(t *testing.T) {
	jwtSecret := "test-secret-key-32-bytes-long!!!"
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	if err := db.AutoMigrate(&models.DockerServer{}, &models.ServerAccessGrant{}, &models.HostPackageUpdate{}, &models.AuditLog{}); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	server := models.DockerServer{
		ID:               1,
		Name:             "test-host",
		HostURL:          "unix:///var/run/docker.sock",
		CredentialPolicy: "save_securely",
	}
	db.Create(&server)

	r, _ := setupTestRouter(t, db, jwtSecret)

	// Generate tokens for viewer, operator, and admin
	viewerToken, _ := auth.GenerateToken(&models.User{ID: 10, Username: "viewer_user", Role: "viewer"}, jwtSecret, time.Hour)
	operatorToken, _ := auth.GenerateToken(&models.User{ID: 20, Username: "operator_user", Role: "operator"}, jwtSecret, time.Hour)
	adminToken, _ := auth.GenerateToken(&models.User{ID: 30, Username: "admin_user", Role: "admin"}, jwtSecret, time.Hour)

	t.Run("viewer cannot trigger package check (403)", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/api/hosts/1/packages/check", bytes.NewBufferString("{}"))
		req.Header.Set("Authorization", "Bearer "+viewerToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Errorf("SECURITY RISK: Expected 403 Forbidden for viewer, got %d", rec.Code)
		}
	})

	t.Run("operator cannot update sudo policy (403)", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/api/hosts/1/sudo-policy", bytes.NewBufferString(`{"sudo_policy":"save_securely"}`))
		req.Header.Set("Authorization", "Bearer "+operatorToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Errorf("SECURITY RISK: Expected 403 Forbidden for operator modifying sudo policy, got %d", rec.Code)
		}
	})

	t.Run("operator cannot clear sudo password (403)", func(t *testing.T) {
		req := httptest.NewRequest("DELETE", "/api/hosts/1/sudo-password", nil)
		req.Header.Set("Authorization", "Bearer "+operatorToken)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Errorf("SECURITY RISK: Expected 403 Forbidden for operator clearing sudo password, got %d", rec.Code)
		}
	})

	t.Run("unauthenticated request rejected (401)", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/api/hosts/1/sudo-policy", bytes.NewBufferString(`{"sudo_policy":"save_securely"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Errorf("SECURITY RISK: Expected 401 Unauthorized for unauthenticated request, got %d", rec.Code)
		}
	})

	t.Run("admin can update sudo policy (200)", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/api/hosts/1/sudo-policy", bytes.NewBufferString(`{"sudo_policy":"save_securely","sudo_password":"admin-pass-123"}`))
		req.Header.Set("Authorization", "Bearer "+adminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("Expected 200 OK for admin updating sudo policy, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("operator can update package manager (200)", func(t *testing.T) {
		req := httptest.NewRequest("PUT", "/api/hosts/1/package-manager", bytes.NewBufferString(`{"package_manager":"apt"}`))
		req.Header.Set("Authorization", "Bearer "+operatorToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("Expected 200 OK for operator updating package manager, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("viewer cannot update package manager (403)", func(t *testing.T) {
		req := httptest.NewRequest("PUT", "/api/hosts/1/package-manager", bytes.NewBufferString(`{"package_manager":"dnf"}`))
		req.Header.Set("Authorization", "Bearer "+viewerToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Errorf("Expected 403 Forbidden for viewer updating package manager, got %d", rec.Code)
		}
	})

	t.Run("invalid package manager rejected (400)", func(t *testing.T) {
		req := httptest.NewRequest("PUT", "/api/hosts/1/package-manager", bytes.NewBufferString(`{"package_manager":"malicious_mgr"}`))
		req.Header.Set("Authorization", "Bearer "+adminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Errorf("Expected 400 Bad Request for invalid package manager, got %d", rec.Code)
		}
	})

	t.Run("viewer cannot trigger stream upgrade (403)", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/api/hosts/1/packages/upgrade/stream", bytes.NewBufferString(`{}`))
		req.Header.Set("Authorization", "Bearer "+viewerToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Errorf("SECURITY RISK: Expected 403 Forbidden for viewer stream upgrade, got %d", rec.Code)
		}
	})

	t.Run("operator can access stream upgrade (checked or challenged, not 403)", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/api/hosts/1/packages/upgrade/stream", bytes.NewBufferString(`{}`))
		req.Header.Set("Authorization", "Bearer "+operatorToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code == http.StatusForbidden {
			t.Errorf("Operator should have access to stream upgrade, but got 403 Forbidden")
		}
	})

	t.Run("viewer cannot create, update, or delete cronjobs (403)", func(t *testing.T) {
		for _, method := range []string{"POST", "PUT", "DELETE"} {
			req := httptest.NewRequest(method, "/api/hosts/1/cronjobs", bytes.NewBufferString(`{}`))
			req.Header.Set("Authorization", "Bearer "+viewerToken)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusForbidden {
				t.Errorf("SECURITY RISK: Expected 403 Forbidden for viewer %s cronjobs, got %d", method, rec.Code)
			}
		}
	})

	t.Run("operator update cronjob rejects invalid payload with 400 (not 403)", func(t *testing.T) {
		req := httptest.NewRequest("PUT", "/api/hosts/1/cronjobs", bytes.NewBufferString(`{"source":"systemd_timer","old_raw_line":"x","schedule":"0 * * * *","command":"/bin/true"}`))
		req.Header.Set("Authorization", "Bearer "+operatorToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Errorf("Expected 400 Bad Request for operator editing systemd_timer, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("viewer cannot inspect process details or signal processes (403)", func(t *testing.T) {
		reqDetails := httptest.NewRequest("GET", "/api/hosts/1/processes/100/details", nil)
		reqDetails.Header.Set("Authorization", "Bearer "+viewerToken)
		recDetails := httptest.NewRecorder()
		r.ServeHTTP(recDetails, reqDetails)
		if recDetails.Code != http.StatusForbidden {
			t.Errorf("SECURITY RISK: Expected 403 Forbidden for viewer process details, got %d", recDetails.Code)
		}

		reqSig := httptest.NewRequest("POST", "/api/hosts/1/processes/100/signal", bytes.NewBufferString(`{"signal":"SIGTERM"}`))
		reqSig.Header.Set("Authorization", "Bearer "+viewerToken)
		reqSig.Header.Set("Content-Type", "application/json")
		recSig := httptest.NewRecorder()
		r.ServeHTTP(recSig, reqSig)
		if recSig.Code != http.StatusForbidden {
			t.Errorf("SECURITY RISK: Expected 403 Forbidden for viewer signaling process, got %d", recSig.Code)
		}
	})

	t.Run("operator cannot signal protected PID 1 or invalid signal (400)", func(t *testing.T) {
		reqPid1 := httptest.NewRequest("POST", "/api/hosts/1/processes/1/signal", bytes.NewBufferString(`{"signal":"SIGKILL"}`))
		reqPid1.Header.Set("Authorization", "Bearer "+operatorToken)
		reqPid1.Header.Set("Content-Type", "application/json")
		recPid1 := httptest.NewRecorder()
		r.ServeHTTP(recPid1, reqPid1)
		if recPid1.Code != http.StatusBadRequest {
			t.Errorf("Expected 400 Bad Request for signaling PID 1, got %d", recPid1.Code)
		}

		reqBadSig := httptest.NewRequest("POST", "/api/hosts/1/processes/100/signal", bytes.NewBufferString(`{"signal":"BADSIG"}`))
		reqBadSig.Header.Set("Authorization", "Bearer "+operatorToken)
		reqBadSig.Header.Set("Content-Type", "application/json")
		recBadSig := httptest.NewRecorder()
		r.ServeHTTP(recBadSig, reqBadSig)
		if recBadSig.Code != http.StatusBadRequest {
			t.Errorf("Expected 400 Bad Request for invalid signal, got %d", recBadSig.Code)
		}
	})
}

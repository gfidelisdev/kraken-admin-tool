package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/time/rate"

	"github.com/kraken/admin-tool/backend/internal/audit"
	"github.com/kraken/admin-tool/backend/internal/auth"
	"github.com/kraken/admin-tool/backend/internal/config"
	"github.com/kraken/admin-tool/backend/internal/database"
	"github.com/kraken/admin-tool/backend/internal/docker"
	"github.com/kraken/admin-tool/backend/internal/host"
	"github.com/kraken/admin-tool/backend/internal/k8s"
	"github.com/kraken/admin-tool/backend/internal/models"
	"github.com/kraken/admin-tool/backend/internal/plugins"
	"github.com/kraken/admin-tool/backend/internal/source"
	"github.com/kraken/admin-tool/backend/internal/system"
	krakews "github.com/kraken/admin-tool/backend/internal/websocket"
)

func main() {
	// Parse optional CLI commands for administrative recovery
	resetAdminPass := flag.String("reset-admin-password", "", "Emergency password reset for admin user")
	resetUser := flag.String("reset-user", "", "Emergency password reset: target username")
	newPassword := flag.String("new-password", "", "Emergency password reset: new password for specified user")
	flag.Parse()

	startTime := time.Now()
	log.Println("[KRAKEN] Starting Kraken Admin Tool Backend...")

	// 1. Configuration
	cfg := config.Load()
	log.Printf("[KRAKEN] Loaded configuration. Environment: %s, Port: %s", cfg.Environment, cfg.Port)

	// 2. Database Initialization (PostgreSQL with SQLite fallback)
	dbHandle, err := database.InitDB(cfg)
	if err != nil {
		log.Fatalf("[KRAKEN] Critical: failed to initialize database: %v", err)
	}

	// CLI Emergency Password Recovery
	if *resetAdminPass != "" || (*resetUser != "" && *newPassword != "") {
		targetUser := "admin"
		targetPass := *resetAdminPass
		if *resetUser != "" {
			targetUser = *resetUser
			targetPass = *newPassword
		}

		if len(targetPass) < 8 {
			log.Fatalf("[RECOVERY] Error: Password must be at least 8 characters long")
		}

		hash, err := bcrypt.GenerateFromPassword([]byte(targetPass), bcrypt.DefaultCost)
		if err != nil {
			log.Fatalf("[RECOVERY] Error hashing password: %v", err)
		}

		var user models.User
		if err := dbHandle.DB.Where("username = ?", targetUser).First(&user).Error; err != nil {
			log.Fatalf("[RECOVERY] Target user '%s' not found: %v", targetUser, err)
		}

		user.PasswordHash = string(hash)
		user.Status = "active"
		if err := dbHandle.DB.Save(&user).Error; err != nil {
			log.Fatalf("[RECOVERY] Failed to update password for '%s': %v", targetUser, err)
		}

		log.Printf("[RECOVERY] SUCCESS: Password for user '%s' has been reset and account set to active.", targetUser)
		os.Exit(0)
	}

	// 3. Connect to Docker & Kubernetes (with graceful degradation)
	dockerService := docker.NewDockerService(cfg.DockerHost, dbHandle.DB)
	k8sService := k8s.NewK8sService(cfg.Kubeconfig)
	k8sService.SetDB(dbHandle.DB)
	k8sService.SetDockerService(dockerService)

	sourceService := source.NewSourceService(dbHandle.DB, dockerService)
	sourceService.StartScheduler(context.Background())
	defer sourceService.StopScheduler()

	// 4. Initialize Handlers
	authHandler := auth.NewHandler(dbHandle.DB, cfg.JWTSecret, cfg.AllowRegistration)
	authHandler.SetAdminRecoveryKey(cfg.AdminRecoveryKey)
	authHandler.SetMicrosoftConfig(cfg.MicrosoftClientID, cfg.MicrosoftTenantID)
	authHandler.SecretsPreconfigured = cfg.SecretsPreconfigured
	authHandler.MissingEnvSecrets = cfg.MissingEnvSecrets
	dockerHandler := docker.NewHandler(dockerService, dbHandle.DB)
	hostHandler := host.NewHandler(dbHandle.DB, dockerService)
	sourceHandler := source.NewHandler(sourceService, dbHandle.DB)
	k8sHandler := k8s.NewHandler(k8sService, dbHandle.DB)
	auditHandler := audit.NewHandler(dbHandle.DB)
	systemHandler := system.NewHandler(dbHandle, dockerService, k8sService, startTime)
	systemHandler.SetSecretsCallbacks(
		cfg.PluginsDir,
		func(newJWT string) { authHandler.SetJWTSecret(newJWT) },
		func(newRec string) { authHandler.SetAdminRecoveryKey(newRec) },
		func(cid, tid string) { authHandler.SetMicrosoftConfig(cid, tid) },
	)
	authHandler.OnSecretsSetup = func(ctx context.Context, req models.InitialSetupRequest, actor string, userID uint) error {
		restart := false
		_, err := systemHandler.ApplySystemSecrets(ctx, models.UpdateSystemSecretsRequest{
			JWTSecret:          req.JWTSecret,
			EncryptionKey:      req.EncryptionKey,
			AdminRecoveryKey:   req.AdminRecoveryKey,
			DBUsername:         req.DBUsername,
			DBPassword:         req.DBPassword,
			MicrosoftClientID:  req.MicrosoftClientID,
			MicrosoftTenantID:  req.MicrosoftTenantID,
			RestartDeployments: &restart,
		}, actor, userID)
		return err
	}
	systemHandler.SetOnOriginsUpdated(func(origins []string) {
		merged := append([]string{}, cfg.CorsOrigins...)
		merged = append(merged, origins...)
		krakews.SetAllowedOrigins(merged)
	})
	authHandler.OnNetworkSetup = func(ctx context.Context, domains []string, ingressEnabled bool, ingressClass string, actor string, userID uint) error {
		standardHTTPS := true
		restart := true
		_, err := systemHandler.ApplyNetworkConfig(ctx, models.UpdateNetworkConfigRequest{
			IngressEnabled:     ingressEnabled,
			Domains:            domains,
			IngressClassName:   ingressClass,
			StandardHTTPSPort:  &standardHTTPS,
			TLSMode:            "auto_self_signed",
			RestartDeployments: &restart,
		}, actor, userID)
		return err
	}
	authHandler.OnTimeSetup = func(tz string, explicitOffset *int64, clientUnixMs int64, actor string, userID uint) error {
		_, err := systemHandler.ApplyTimeConfig(tz, explicitOffset, clientUnixMs, actor, userID)
		return err
	}
	systemHandler.EnsureBootNetworkConfig(context.Background())

	pluginsManager, pErr := plugins.NewManager(context.Background(), dbHandle.DB, dockerService, cfg.PluginsDir)
	if pErr != nil {
		log.Printf("[PLUGINS] Warning: failed to initialize plugins manager: %v", pErr)
	} else {
		pluginsManager.SetK8sService(k8sService)
		dockerService.SetCredentialResolver(pluginsManager)
		pluginsManager.SetMicrosoftTokenProvider(func(ctx context.Context, scope string) (string, *models.MicrosoftSessionAccount, error) {
			if authHandler.MSBroker == nil {
				return "", nil, nil
			}
			claims := auth.GetUserFromContext(ctx)
			if claims != nil && claims.ID != "" {
				tok, acc, err := authHandler.MSBroker.GetScopedToken(ctx, claims.ID, scope)
				if err == nil && tok != "" {
					return tok, acc, nil
				}
			}
			// Fallback: look up active session by UserID if claims.ID is not found or claims is nil
			var targetUserID uint
			if claims != nil && claims.UserID > 0 {
				targetUserID = claims.UserID
			}
			if targetUserID > 0 {
				tok, acc, err := authHandler.MSBroker.GetScopedTokenForUser(ctx, targetUserID, scope)
				if err == nil && tok != "" {
					return tok, acc, nil
				}
			}
			return "", nil, nil
		})
		pluginsManager.SetMicrosoftSessionRevoker(func(userID uint, sessionID string) {
			if authHandler.MSBroker == nil {
				return
			}
			if sessionID != "" {
				authHandler.MSBroker.DeleteSession(sessionID)
			}
			if userID > 0 {
				authHandler.MSBroker.DeleteUserSessions(userID)
			}
		})
	}
	pluginsHandler := plugins.NewHandler(pluginsManager)

	// Microsoft-authenticated JWTs are only valid while their in-memory broker session exists
	auth.SetSessionValidator(func(c *auth.Claims) bool {
		if c == nil || c.AuthProvider != "microsoft" {
			return true
		}
		return authHandler.MSBroker != nil && authHandler.MSBroker.IsSessionActive(c.ID)
	})

	// Rate limiter for sensitive auth endpoints (5 burst, 1 request per 2s per IP)
	authRateLimiter := auth.NewIPRateLimiter(rate.Every(2*time.Second), 5)
	authRateLimiter.SetTrustedProxies(cfg.TrustedProxies)

	// 5. Setup Chi Router & Middleware
	r := chi.NewRouter()

	r.Use(chimiddleware.RequestID)
	r.Use(chimiddleware.RealIP)
	r.Use(chimiddleware.Logger)
	r.Use(chimiddleware.Recoverer)

	// Security Headers & Request Body Size Limiting
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
			w.Header().Set("X-XSS-Protection", "1; mode=block")

			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, 10<<20) // 10MB maximum
			}
			next.ServeHTTP(w, r)
		})
	})

	// Encoded slashes/backslashes in resource-name path segments are never valid; reject them before routing
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/docker/stacks/") || strings.HasPrefix(r.URL.Path, "/api/plugins/") {
				raw := strings.ToLower(r.URL.RawPath)
				if strings.Contains(raw, "%2f") || strings.Contains(raw, "%5c") {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid path"})
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	})

	r.Use(cors.Handler(cors.Options{
		AllowedOrigins: cfg.CorsOrigins,
		AllowOriginFunc: func(r *http.Request, origin string) bool {
			for _, o := range cfg.CorsOrigins {
				if o == "*" || strings.EqualFold(o, origin) {
					return true
				}
			}
			return false
		},
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token", "X-Server-ID", "X-Host-Password", "X-Host-Key", "X-Host-Key-Passphrase", "X-Sudo-Password"},
		ExposedHeaders:   []string{"Link"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	krakews.SetAllowedOrigins(cfg.CorsOrigins)

	// Health check endpoint
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	// Public AI Guide for Plugin Developers
	r.Get("/api/plugins/ai-guide", pluginsHandler.GetAIGuideHandler)

	// Public Auth endpoints
	r.Route("/api/auth", func(r chi.Router) {
		r.Get("/setup-status", authHandler.GetSetupStatus)
		r.With(authRateLimiter.Middleware("Too many setup attempts. Please wait before trying again.")).Post("/setup", authHandler.CompleteInitialSetup)
		r.With(authRateLimiter.Middleware("Too many registration attempts. Please wait before trying again.")).Post("/register", authHandler.Register)
		r.With(authRateLimiter.Middleware("Too many login attempts. Please wait before trying again.")).Post("/login", authHandler.Login)
		r.With(authRateLimiter.Middleware("Too many login attempts. Please wait before trying again.")).Post("/microsoft/device-code", authHandler.StartMicrosoftDeviceLogin)
		r.Post("/microsoft/poll", authHandler.PollMicrosoftDeviceLogin)
		r.With(authRateLimiter.Middleware("Too many recovery attempts. Please wait before trying again.")).Post("/recover-password", authHandler.RequestPasswordRecovery)
		r.With(authRateLimiter.Middleware("Too many recovery attempts. Please wait before trying again.")).Post("/recover-password/otp", authHandler.RecoverPasswordViaOTP)
		r.With(authRateLimiter.Middleware("Too many recovery attempts. Please wait before trying again.")).Post("/admin-recovery", authHandler.MasterAdminRecovery)
	})

	// Protected Endpoints
	r.Group(func(r chi.Router) {
		r.Use(auth.AuthMiddlewareWithProvider(authHandler.GetJWTSecret))

		// Profile & Ticket & Account (All authenticated users: admin, operator, viewer)
		r.Get("/api/auth/me", authHandler.Me)
		r.Get("/api/users/me/dashboard", authHandler.GetDashboardLayout)
		r.Put("/api/users/me/dashboard", authHandler.SaveDashboardLayout)
		r.Post("/api/auth/logout", authHandler.Logout)
		r.Post("/api/auth/refresh", authHandler.Refresh)
		r.Post("/api/auth/change-password", authHandler.ChangePassword)
		r.Post("/api/auth/ws-ticket", authHandler.CreateWSTicket)
		r.Get("/api/auth/otp/setup", authHandler.SetupOTP)
		r.Post("/api/auth/otp/verify-setup", authHandler.VerifyOTPSetup)
		r.Post("/api/auth/otp/disable", authHandler.DisableOTP)

		// User & Access Management (Admin only)
		r.Group(func(adminAuth chi.Router) {
			adminAuth.Use(auth.RequireRole("admin"))
			adminAuth.Get("/api/auth/users", authHandler.ListUsers)
			adminAuth.Post("/api/auth/users/{id}/approve", authHandler.ApproveUser)
			adminAuth.Post("/api/auth/users/{id}/reject", authHandler.RejectUser)
			adminAuth.Put("/api/auth/users/{id}/role", authHandler.UpdateUserRole)
			adminAuth.Delete("/api/auth/users/{id}", authHandler.DeleteUser)
			adminAuth.Post("/api/auth/users/{id}/reset-password", authHandler.AdminResetPassword)

			// Password recovery requests
			adminAuth.Get("/api/auth/password-recovery-requests", authHandler.ListPasswordRecoveryRequests)
			adminAuth.Post("/api/auth/password-recovery-requests/{id}/resolve", authHandler.ResolvePasswordRecoveryRequest)
			adminAuth.Post("/api/auth/password-recovery-requests/{id}/reject", authHandler.RejectPasswordRecoveryRequest)
		})

		// System Status, Network & Secrets Configuration
		r.Get("/api/system/status", systemHandler.StatusHandler)
		r.Get("/api/system/network-config", systemHandler.GetNetworkConfigHandler)
		r.With(auth.RequireRole("admin")).Put("/api/system/network-config", systemHandler.UpdateNetworkConfigHandler)
		r.With(auth.RequireRole("admin")).Put("/api/system/time-config", systemHandler.UpdateTimeConfigHandler)
		r.With(auth.RequireRole("admin")).Post("/api/system/network-config/regenerate-cert", systemHandler.RegenerateCertificateHandler)
		r.With(auth.RequireRole("admin")).Get("/api/system/secrets", systemHandler.GetSecretsStatusHandler)
		r.With(auth.RequireRole("admin")).Put("/api/system/secrets", systemHandler.UpdateSecretsHandler)

		// Audit Logs (Restricted to Admin only)
		r.With(auth.RequireRole("admin")).Get("/api/audit-logs", auditHandler.ListLogsHandler)

		// Docker Endpoints
		r.Route("/api/docker", func(r chi.Router) {
			// Servers: Read-only for all, Server management restricted to Admin only
			r.Get("/servers", dockerHandler.ListServersHandler)
			r.Get("/servers/status/stream", dockerHandler.StreamServersStatusHandler)

			r.Group(func(srvRouter chi.Router) {
				srvRouter.Use(auth.RequireRoles("admin", "operator"))
				srvRouter.Post("/servers", dockerHandler.CreateServerHandler)
				srvRouter.Post("/servers/test", dockerHandler.TestServerHandler)
				srvRouter.Post("/servers/test/stream", dockerHandler.TestServerStreamHandler)
				srvRouter.Put("/servers/{id}", dockerHandler.UpdateServerHandler)
				srvRouter.Delete("/servers/{id}", dockerHandler.DeleteServerHandler)
			})
			r.With(auth.RequireRole("admin")).Post("/servers/{id}/default", dockerHandler.SetDefaultServerHandler)
			r.With(auth.RequireRole("admin")).Get("/servers/{id}/access", dockerHandler.GetServerAccessHandler)
			r.With(auth.RequireRole("admin")).Put("/servers/{id}/access", dockerHandler.UpdateServerAccessHandler)

			// Containers: List for all, mutations restricted to Admin & Operator
			r.Get("/containers", dockerHandler.ListContainersHandler)

			r.Group(func(opRouter chi.Router) {
				opRouter.Use(auth.RequireRoles("admin", "operator"))
				opRouter.Post("/containers/{id}/start", dockerHandler.StartContainerHandler)
				opRouter.Post("/containers/{id}/stop", dockerHandler.StopContainerHandler)
				opRouter.Post("/containers/{id}/restart", dockerHandler.RestartContainerHandler)
				opRouter.Delete("/containers/{id}", dockerHandler.RemoveContainerHandler)
			})
			r.With(auth.RequireRole("admin")).Get("/containers/{id}/inspect", dockerHandler.InspectContainerHandler)

			// Compose Stacks: List & Detail for all, mutations restricted to Admin & Operator
			r.Get("/stacks", dockerHandler.ListComposeStacksHandler)
			r.Get("/stacks/{name}", dockerHandler.GetComposeStackHandler)
			r.Get("/stacks/{name}/yaml", dockerHandler.GetComposeStackYAMLHandler)

			r.Group(func(opRouter chi.Router) {
				opRouter.Use(auth.RequireRoles("admin", "operator"))
				opRouter.Post("/stacks/{name}/start", dockerHandler.StartComposeStackHandler)
				opRouter.Post("/stacks/{name}/stop", dockerHandler.StopComposeStackHandler)
				opRouter.Post("/stacks/{name}/restart", dockerHandler.RestartComposeStackHandler)
				opRouter.Post("/stacks/{name}/services/{service}/restart", dockerHandler.RestartComposeServiceHandler)
				opRouter.Post("/stacks/{name}/redeploy", dockerHandler.RedeployComposeStackHandler)
				opRouter.Delete("/stacks/{name}", dockerHandler.RemoveComposeStackHandler)
				opRouter.Post("/stacks/deploy", dockerHandler.DeployComposeStackHandler)
				opRouter.Put("/stacks/{name}/yaml", dockerHandler.UpdateComposeStackYAMLHandler)
			})
			r.With(auth.RequireRole("admin")).Get("/stacks/{name}/inspect", dockerHandler.InspectComposeStackHandler)

			// Images: List & Search for all, Pull & Delete restricted to Admin & Operator
			r.Get("/images", dockerHandler.ListImagesHandler)
			r.Get("/images/search", dockerHandler.SearchImagesHandler)
			r.Get("/images/updates", dockerHandler.CheckImageUpdatesHandler)
			r.Get("/images/dockerfile", dockerHandler.GetImageDockerfileHandler)
			r.Get("/images/{id}/dockerfile", dockerHandler.GetImageDockerfileHandler)

			r.Group(func(opRouter chi.Router) {
				opRouter.Use(auth.RequireRoles("admin", "operator"))
				opRouter.Post("/images/pull", dockerHandler.PullImageHandler)
				opRouter.Post("/images/pull/stream", dockerHandler.PullImageStreamHandler)
				opRouter.Delete("/images/{id}", dockerHandler.RemoveImageHandler)
				opRouter.Put("/images/dockerfile", dockerHandler.SaveImageDockerfileHandler)
				opRouter.Post("/images/build/stream", dockerHandler.BuildImageStreamHandler)
				opRouter.Post("/images/update", dockerHandler.UpdateImageHandler)
			})
		})

		// Host & Server Management Endpoints (Package updates, Sudo policy, Source directories)
		r.Route("/api/hosts", func(r chi.Router) {
			// Read-only package info and active upgrade queries for all authenticated users
			r.Get("/packages/upgrade/active", hostHandler.ListActiveUpgradeJobsHandler)
			r.Get("/{id}/packages", hostHandler.GetPackageStatusHandler)
			r.Get("/{id}/packages/upgrade/active", hostHandler.GetActiveUpgradeJobHandler)
			r.Get("/{id}/cronjobs", hostHandler.ListCronjobsHandler)
			r.Get("/{id}/processes", hostHandler.ListProcessesHandler)
			r.Get("/{id}/source-dirs", sourceHandler.ListSearchDirsHandler)
			r.Get("/{id}/sources/links", sourceHandler.ListSourceLinksHandler)
			r.Get("/{id}/sources/files", sourceHandler.ListDiscoveredFilesHandler)

			// Package & workload source operations restricted to Admin & Operator
			r.Group(func(opRouter chi.Router) {
				opRouter.Use(auth.RequireRoles("admin", "operator"))
				opRouter.Get("/{id}/sources/content", sourceHandler.GetSourceContentHandler)
				opRouter.Post("/{id}/packages/check", hostHandler.CheckPackagesHandler)
				opRouter.Post("/{id}/packages/upgrade", hostHandler.UpgradePackagesHandler)
				opRouter.Post("/{id}/packages/upgrade/stream", hostHandler.UpgradePackagesStreamHandler)
				opRouter.Get("/{id}/packages/upgrade/stream", hostHandler.UpgradePackagesStreamHandler)
				opRouter.Put("/{id}/package-manager", hostHandler.UpdatePackageManagerHandler)
				opRouter.Post("/{id}/cronjobs", hostHandler.CreateCronjobHandler)
				opRouter.Put("/{id}/cronjobs", hostHandler.UpdateCronjobHandler)
				opRouter.Delete("/{id}/cronjobs", hostHandler.DeleteCronjobHandler)
				opRouter.Get("/{id}/processes/{pid}/details", hostHandler.GetProcessDetailsHandler)
				opRouter.Post("/{id}/processes/{pid}/signal", hostHandler.SignalProcessHandler)
				opRouter.Post("/{id}/sources/links/{linkId}/confirm", sourceHandler.ConfirmSourceLinkHandler)
				opRouter.Post("/{id}/sources/links/{linkId}/reject", sourceHandler.RejectSourceLinkHandler)
				opRouter.Post("/{id}/sources/bind", sourceHandler.BindSourceHandler)
				opRouter.Post("/{id}/sources/unbind", sourceHandler.UnbindSourceHandler)
			})

			// Host credential and sudo policy management restricted to Admin only
			r.Group(func(adminRouter chi.Router) {
				adminRouter.Use(auth.RequireRole("admin"))
				adminRouter.Post("/{id}/sudo-policy", hostHandler.UpdateSudoPolicyHandler)
				adminRouter.Delete("/{id}/sudo-password", hostHandler.ClearSudoPasswordHandler)
				adminRouter.Post("/provision-key", hostHandler.ProvisionKeyHandler)
				adminRouter.Post("/{id}/source-dirs", sourceHandler.CreateSearchDirHandler)
				adminRouter.Put("/{id}/source-dirs/{dirId}", sourceHandler.UpdateSearchDirHandler)
				adminRouter.Delete("/{id}/source-dirs/{dirId}", sourceHandler.DeleteSearchDirHandler)
				adminRouter.Post("/{id}/sources/scan", sourceHandler.ScanSourcesHandler)
			})
		})

		// Kubernetes Endpoints
		r.Route("/api/k8s", func(r chi.Router) {
			// Read-only for all
			r.Get("/pods", k8sHandler.ListPodsHandler)
			r.Get("/deployments", k8sHandler.ListDeploymentsHandler)

			// Workload mutations restricted to Admin & Operator
			r.Group(func(opRouter chi.Router) {
				opRouter.Use(auth.RequireRoles("admin", "operator"))
				opRouter.Delete("/pods/{namespace}/{name}", k8sHandler.DeletePodHandler)
				opRouter.Post("/deployments/{namespace}/{name}/scale", k8sHandler.ScaleDeploymentHandler)
				opRouter.Post("/deployments/{namespace}/{name}/restart", k8sHandler.RestartDeploymentHandler)
			})

			// Investigation tools restricted to Admin
			r.With(auth.RequireRole("admin")).Get("/pods/{namespace}/{name}/describe", k8sHandler.DescribePodHandler)
			r.With(auth.RequireRole("admin")).Get("/deployments/{namespace}/{name}/describe", k8sHandler.DescribeDeploymentHandler)
		})

		// Plugins & Store Endpoints
		r.Route("/api/plugins", func(r chi.Router) {
			// Read-only / AI guide (All authenticated users)
			r.Get("/", pluginsHandler.ListPluginsHandler)
			r.Get("/store", pluginsHandler.ListStorePluginsHandler)
			r.Get("/ai-guide", pluginsHandler.GetAIGuideHandler)
			r.Get("/{id}/worker.js", pluginsHandler.GetWorkerJSHandler)
			r.Post("/{id}/enable", pluginsHandler.EnablePluginHandler)
			r.Post("/{id}/disable", pluginsHandler.DisablePluginHandler)

			// Execution and Vault operations restricted to Admin & Operator
			r.Group(func(opRouter chi.Router) {
				opRouter.Use(auth.RequireRoles("admin", "operator"))
				opRouter.Post("/{id}/call", pluginsHandler.CallPluginHandler)
				opRouter.Get("/{id}/secrets", pluginsHandler.ListPluginSecretsHandler)
				opRouter.Post("/{id}/secrets", pluginsHandler.PutPluginSecretHandler)
				opRouter.Delete("/{id}/secrets/{name}", pluginsHandler.DeletePluginSecretHandler)
				opRouter.Post("/{id}/vault/secrets/list", pluginsHandler.ListVaultSecretsHandler)
				opRouter.Post("/{id}/vault/secrets", pluginsHandler.PutVaultSecretHandler)
				opRouter.Post("/{id}/vault/test", pluginsHandler.TestVaultConnectionHandler)
			})

			// Admin-only operations: Upload, URL install, delete, catalog & key management
			r.Group(func(adminRouter chi.Router) {
				adminRouter.Use(auth.RequireRole("admin"))
				adminRouter.Post("/inspect-upload", pluginsHandler.InspectUploadHandler)
				adminRouter.Post("/inspect-url", pluginsHandler.InspectURLHandler)
				adminRouter.Post("/inspect-directory", pluginsHandler.InspectDirectoryHandler)
				adminRouter.Post("/install-upload", pluginsHandler.InstallUploadHandler)
				adminRouter.Post("/install-url", pluginsHandler.InstallURLHandler)
				adminRouter.Post("/install-directory", pluginsHandler.InstallDirectoryHandler)
				adminRouter.Post("/{id}/rebuild", pluginsHandler.RebuildPluginHandler)
				adminRouter.Put("/{id}/global", pluginsHandler.SetPluginGlobalHandler)
				adminRouter.Delete("/{id}", pluginsHandler.DeletePluginHandler)

				adminRouter.Get("/catalogs", pluginsHandler.ListCatalogSourcesHandler)
				adminRouter.Post("/catalogs", pluginsHandler.CreateCatalogSourceHandler)
				adminRouter.Delete("/catalogs/{id}", pluginsHandler.DeleteCatalogSourceHandler)
				adminRouter.Post("/catalogs/{id}/sync", pluginsHandler.SyncCatalogSourceHandler)

				adminRouter.Get("/trusted-keys", pluginsHandler.ListTrustedKeysHandler)
				adminRouter.Post("/trusted-keys", pluginsHandler.CreateTrustedKeyHandler)
				adminRouter.Delete("/trusted-keys/{id}", pluginsHandler.DeleteTrustedKeyHandler)
			})
		})

		// WebSockets (Protected by AuthMiddleware via Bearer header or single-use ?ticket=)
		r.Route("/api/ws", func(r chi.Router) {
			r.Get("/docker/logs", krakews.HandleDockerLogs(dockerService, dbHandle.DB))
			r.Get("/k8s/logs", krakews.HandleK8sLogs(k8sService, dbHandle.DB))

			// Interactive shells are restricted to Admin
			r.With(auth.RequireRole("admin")).Get("/docker/exec", krakews.HandleDockerExec(dockerService, dbHandle.DB))
			r.With(auth.RequireRole("admin")).Get("/k8s/exec", krakews.HandleK8sExec(k8sService, dbHandle.DB))
		})
	})

	// 6. HTTP Server & Graceful Shutdown
	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 30 * time.Second,
		WriteTimeout:      0, // 0 for unbounded streaming / WebSockets / long builds
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("[KRAKEN] Server listening on http://0.0.0.0:%s", cfg.Port)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("[KRAKEN] Server failure: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	<-quit

	log.Println("[KRAKEN] Shutting down server gracefully...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		log.Printf("[KRAKEN] Server forced to shutdown: %v", err)
	}

	log.Println("[KRAKEN] Server stopped cleanly.")
}

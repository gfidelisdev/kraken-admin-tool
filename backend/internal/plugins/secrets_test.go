package plugins_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/kraken/admin-tool/backend/internal/auth"
	krakencrypto "github.com/kraken/admin-tool/backend/internal/crypto"
	"github.com/kraken/admin-tool/backend/internal/models"
	"github.com/kraken/admin-tool/backend/internal/plugins"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupSecretsTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dbPath := t.TempDir() + "/test_plugin_secrets.db"
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&models.InstalledPlugin{},
		&models.UserPluginState{},
		&models.PluginKVStore{},
		&models.PluginSecret{},
		&models.AuditLog{},
	); err != nil {
		t.Fatalf("migration failed: %v", err)
	}
	return db
}

func registerTestPlugin(t *testing.T, db *gorm.DB, id string, runtimeType string, perms []string) {
	t.Helper()
	manifest := models.PluginManifest{
		ID:          id,
		Name:        "Test Plugin " + id,
		Version:     "1.0.0",
		Permissions: perms,
		Runtime: models.PluginRuntimeConfig{
			Type: runtimeType,
		},
	}
	manifestBytes, _ := json.Marshal(manifest)
	permsBytes, _ := json.Marshal(perms)
	db.Create(&models.InstalledPlugin{
		PluginID:           id,
		Name:               manifest.Name,
		Version:            manifest.Version,
		RuntimeType:        runtimeType,
		Status:             "enabled",
		GrantedPermissions: string(permsBytes),
		ManifestJSON:       string(manifestBytes),
	})
}

func TestPluginSecrets_CRUD_EncryptionAndIsolation(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "test-master-key-for-plugin-secrets-1234567890")
	krakencrypto.ReloadKeys()

	db := setupSecretsTestDB(t)
	registerTestPlugin(t, db, "com.example.db-a", "none", []string{"storage:kv", "storage:secrets"})
	registerTestPlugin(t, db, "com.example.db-b", "none", []string{"storage:kv", "storage:secrets"})
	registerTestPlugin(t, db, "com.example.no-perm", "none", []string{"storage:kv"})

	mgr, err := plugins.NewManager(context.Background(), db, nil, t.TempDir())
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	ctx := context.Background()
	const userA uint = 10
	const userB uint = 20

	// 1. Permission enforcement: plugin without storage:secrets is rejected
	if _, err := mgr.CallPlugin(ctx, "com.example.no-perm", "secrets.set", map[string]interface{}{
		"name":  "db_pwd",
		"value": "s3cr3t",
	}, "alice", "operator", userA); err == nil {
		t.Fatalf("expected permission error for plugin without storage:secrets")
	}

	// 2. Direct secrets.get via CallPlugin is always forbidden
	if _, err := mgr.CallPlugin(ctx, "com.example.db-a", "secrets.get", "db_pwd", "alice", "admin", userA); err == nil {
		t.Fatalf("expected secrets.get via CallPlugin to be forbidden")
	}

	// 3. Store secret for User A in Plugin A
	rawSecret := "MySuperSecretDBPass!2026"
	setRes, err := mgr.CallPlugin(ctx, "com.example.db-a", "secrets.set", map[string]interface{}{
		"name":         "prod_pg_password",
		"value":        rawSecret,
		"content_type": "password",
		"description":  "PostgreSQL production password",
	}, "alice", "operator", userA)
	if err != nil {
		t.Fatalf("secrets.set failed: %v", err)
	}
	meta, ok := setRes.(*models.PluginSecretMetadata)
	if !ok {
		t.Fatalf("expected *models.PluginSecretMetadata, got %T", setRes)
	}
	if meta.Name != "prod_pg_password" || meta.ContentType != "password" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}

	// 4. Verify stored DB row is AES-256-GCM encrypted ("enc:v1:...") and NOT plaintext
	var row models.PluginSecret
	if err := db.Where("plugin_id = ? AND name = ? AND user_id = ?", "com.example.db-a", "prod_pg_password", userA).First(&row).Error; err != nil {
		t.Fatalf("expected DB row to exist: %v", err)
	}
	if !strings.HasPrefix(row.EncryptedValue, "enc:v1:") {
		t.Fatalf("expected encrypted value with enc:v1: prefix, got %q", row.EncryptedValue)
	}
	if strings.Contains(row.EncryptedValue, rawSecret) {
		t.Fatalf("encrypted value must not contain plaintext secret")
	}

	// Verify EncryptedValue is never serialized in JSON
	rowJSON, _ := json.Marshal(row)
	if strings.Contains(string(rowJSON), row.EncryptedValue) || strings.Contains(string(rowJSON), rawSecret) {
		t.Fatalf("PluginSecret JSON marshaling leaked secret value: %s", string(rowJSON))
	}

	// 5. Server-side JIT decrypt returns exact plaintext for User A + Plugin A
	decrypted, err := mgr.GetPluginSecretValue("com.example.db-a", "prod_pg_password", userA)
	if err != nil {
		t.Fatalf("GetPluginSecretValue failed: %v", err)
	}
	if decrypted != rawSecret {
		t.Fatalf("expected %q, got %q", rawSecret, decrypted)
	}

	// 6. Per-user isolation: User B cannot see or decrypt User A's secret
	if _, err := mgr.GetPluginSecretValue("com.example.db-a", "prod_pg_password", userB); err == nil {
		t.Fatalf("expected error: User B must not access User A's secret")
	}
	listB, err := mgr.CallPlugin(ctx, "com.example.db-a", "secrets.list", nil, "bob", "operator", userB)
	if err != nil {
		t.Fatalf("secrets.list for User B failed: %v", err)
	}
	if len(listB.(*models.ListPluginSecretsResponse).Secrets) != 0 {
		t.Fatalf("expected 0 secrets for User B, got %+v", listB)
	}

	// 7. Cross-plugin isolation: Plugin B cannot see or decrypt Plugin A's secret for User A
	if _, err := mgr.GetPluginSecretValue("com.example.db-b", "prod_pg_password", userA); err == nil {
		t.Fatalf("expected error: Plugin B must not access Plugin A's secret")
	}

	// 8. secrets.has and secrets.list for User A
	hasRes, err := mgr.CallPlugin(ctx, "com.example.db-a", "secrets.has", map[string]interface{}{"name": "prod_pg_password"}, "alice", "operator", userA)
	if err != nil {
		t.Fatalf("secrets.has failed: %v", err)
	}
	if hasMap := hasRes.(map[string]interface{}); hasMap["exists"] != true {
		t.Fatalf("expected exists=true, got %+v", hasMap)
	}

	// 9. Key rotation compatibility via ENCRYPTION_KEY_PREVIOUS
	t.Setenv("ENCRYPTION_KEY_PREVIOUS", "test-master-key-for-plugin-secrets-1234567890")
	t.Setenv("ENCRYPTION_KEY", "rotated-new-master-key-9999999999")
	krakencrypto.ReloadKeys()

	decryptedAfterRotation, err := mgr.GetPluginSecretValue("com.example.db-a", "prod_pg_password", userA)
	if err != nil {
		t.Fatalf("GetPluginSecretValue after key rotation failed: %v", err)
	}
	if decryptedAfterRotation != rawSecret {
		t.Fatalf("expected %q after rotation, got %q", rawSecret, decryptedAfterRotation)
	}

	// 10. secrets.delete removes the secret
	if _, err := mgr.CallPlugin(ctx, "com.example.db-a", "secrets.delete", map[string]interface{}{"name": "prod_pg_password"}, "alice", "operator", userA); err != nil {
		t.Fatalf("secrets.delete failed: %v", err)
	}
	if _, err := mgr.GetPluginSecretValue("com.example.db-a", "prod_pg_password", userA); err == nil {
		t.Fatalf("expected deleted secret to be inaccessible")
	}
}

func TestPluginSecrets_HTTPHandlers(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "http-handler-test-key-abcdef")
	krakencrypto.ReloadKeys()

	db := setupSecretsTestDB(t)
	registerTestPlugin(t, db, "com.example.sql", "container", []string{"storage:kv", "storage:secrets"})

	mgr, err := plugins.NewManager(context.Background(), db, nil, t.TempDir())
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	h := plugins.NewHandler(mgr)

	r := chi.NewRouter()
	r.Get("/api/plugins/{id}/secrets", h.ListPluginSecretsHandler)
	r.Post("/api/plugins/{id}/secrets", h.PutPluginSecretHandler)
	r.Delete("/api/plugins/{id}/secrets/{name}", h.DeletePluginSecretHandler)

	userCtx := func(req *http.Request, role string, userID uint) *http.Request {
		return req.WithContext(auth.WithUserContext(req.Context(), &auth.Claims{
			UserID:   userID,
			Username: "alice",
			Role:     role,
		}))
	}

	// Viewer is forbidden
	reqForbidden := userCtx(httptest.NewRequest(http.MethodGet, "/api/plugins/com.example.sql/secrets", nil), "viewer", 1)
	recForbidden := httptest.NewRecorder()
	r.ServeHTTP(recForbidden, reqForbidden)
	if recForbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer, got %d", recForbidden.Code)
	}

	// Operator creates secret
	body := bytes.NewBufferString(`{"name":"mysql_pwd","value":"topsecret!","content_type":"password"}`)
	reqPost := userCtx(httptest.NewRequest(http.MethodPost, "/api/plugins/com.example.sql/secrets", body), "operator", 1)
	recPost := httptest.NewRecorder()
	r.ServeHTTP(recPost, reqPost)
	if recPost.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", recPost.Code, recPost.Body.String())
	}
	if strings.Contains(recPost.Body.String(), "topsecret!") {
		t.Fatalf("POST response leaked plaintext secret: %s", recPost.Body.String())
	}

	// Operator lists secrets (metadata only)
	reqList := userCtx(httptest.NewRequest(http.MethodGet, "/api/plugins/com.example.sql/secrets", nil), "operator", 1)
	recList := httptest.NewRecorder()
	r.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recList.Code, recList.Body.String())
	}
	if strings.Contains(recList.Body.String(), "topsecret!") {
		t.Fatalf("GET list response leaked plaintext secret: %s", recList.Body.String())
	}
	var listResp models.ListPluginSecretsResponse
	if err := json.Unmarshal(recList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("failed to decode list response: %v", err)
	}
	if len(listResp.Secrets) != 1 || listResp.Secrets[0].Name != "mysql_pwd" {
		t.Fatalf("unexpected list response: %+v", listResp)
	}

	// Operator deletes secret
	reqDel := userCtx(httptest.NewRequest(http.MethodDelete, "/api/plugins/com.example.sql/secrets/mysql_pwd", nil), "operator", 1)
	recDel := httptest.NewRecorder()
	r.ServeHTTP(recDel, reqDel)
	if recDel.Code != http.StatusOK {
		t.Fatalf("expected 200 on delete, got %d: %s", recDel.Code, recDel.Body.String())
	}
}

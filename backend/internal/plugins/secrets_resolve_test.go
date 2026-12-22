package plugins

import (
	"context"
	"encoding/json"
	"testing"

	krakencrypto "github.com/kraken/admin-tool/backend/internal/crypto"
	"github.com/kraken/admin-tool/backend/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestResolvePayloadSecrets_NestedJIT(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "jit-resolve-test-key-0123456789")
	krakencrypto.ReloadKeys()

	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/jit.db"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.InstalledPlugin{}, &models.UserPluginState{}, &models.PluginKVStore{}, &models.PluginSecret{}, &models.AuditLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	manifest := models.PluginManifest{
		ID:          "com.example.pg",
		Name:        "PG Plugin",
		Version:     "1.0.0",
		Permissions: []string{"storage:secrets"},
		Runtime:     models.PluginRuntimeConfig{Type: "container"},
	}
	mBytes, _ := json.Marshal(manifest)
	pBytes, _ := json.Marshal(manifest.Permissions)
	db.Create(&models.InstalledPlugin{
		PluginID:           manifest.ID,
		Name:               manifest.Name,
		Version:            manifest.Version,
		RuntimeType:        "container",
		Status:             "enabled",
		GrantedPermissions: string(pBytes),
		ManifestJSON:       string(mBytes),
	})

	mgr, err := NewManager(context.Background(), db, nil, t.TempDir())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	const userID uint = 7
	if _, err := mgr.PutPluginSecret(context.Background(), manifest.ID, models.PutPluginSecretRequest{
		Name:  "pg_pass",
		Value: "UltraSecret#42",
	}, userID, "alice"); err != nil {
		t.Fatalf("PutPluginSecret: %v", err)
	}

	original := map[string]interface{}{
		"host":     "db.internal",
		"password": "$secret:pg_pass",
		"nested": map[string]interface{}{
			"alt_password": map[string]interface{}{"$secret": "pg_pass"},
		},
		"list": []interface{}{"plain", "$secret:pg_pass"},
	}

	resolved, err := mgr.resolvePayloadSecrets(manifest.ID, original, userID)
	if err != nil {
		t.Fatalf("resolvePayloadSecrets failed: %v", err)
	}

	resMap := resolved.(map[string]interface{})
	if resMap["password"] != "UltraSecret#42" {
		t.Fatalf("expected resolved password, got %v", resMap["password"])
	}
	if resMap["nested"].(map[string]interface{})["alt_password"] != "UltraSecret#42" {
		t.Fatalf("expected resolved nested $secret object, got %v", resMap["nested"])
	}
	if resMap["list"].([]interface{})[1] != "UltraSecret#42" {
		t.Fatalf("expected resolved slice element, got %v", resMap["list"])
	}

	// Original payload must remain untouched
	if original["password"] != "$secret:pg_pass" {
		t.Fatalf("original payload was mutated: %v", original["password"])
	}

	// Missing secret must fail cleanly
	if _, err := mgr.resolvePayloadSecrets(manifest.ID, map[string]interface{}{"password": "$secret:does_not_exist"}, userID); err == nil {
		t.Fatalf("expected error for missing secret reference")
	}

	// Different user must fail cleanly
	if _, err := mgr.resolvePayloadSecrets(manifest.ID, original, userID+1); err == nil {
		t.Fatalf("expected error when resolving another user's secret")
	}
}

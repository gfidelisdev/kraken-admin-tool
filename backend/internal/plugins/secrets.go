package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/kraken/admin-tool/backend/internal/audit"
	krakencrypto "github.com/kraken/admin-tool/backend/internal/crypto"
	"github.com/kraken/admin-tool/backend/internal/models"
)

const (
	pluginSecretRefPrefix   = "$secret:"
	maxSecretResolveDepth   = 16
)

var pluginSecretNameRegex = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`)

func validatePluginSecretName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", errors.New("secret name is required")
	}
	if !pluginSecretNameRegex.MatchString(trimmed) {
		return "", fmt.Errorf("invalid secret name '%s': must be 1-128 chars, start with alphanumeric, and contain only [a-zA-Z0-9._:-]", trimmed)
	}
	return trimmed, nil
}

func (m *Manager) loadPluginWithSecretsPermission(pluginID string, userID uint) (*models.InstalledPlugin, error) {
	if m.db == nil {
		return nil, errors.New("database not initialized")
	}
	m.mu.RLock()
	var p models.InstalledPlugin
	err := m.db.Where("plugin_id = ?", pluginID).First(&p).Error
	m.mu.RUnlock()
	if err != nil {
		return nil, errors.New("plugin not found")
	}

	if !p.EnabledForAll {
		if userID > 0 {
			var userState models.UserPluginState
			if err := m.db.Where("user_id = ? AND plugin_id = ?", userID, pluginID).First(&userState).Error; err == nil {
				if userState.Status != "enabled" {
					return nil, fmt.Errorf("plugin '%s' is not enabled for this user", pluginID)
				}
			} else if p.Status != "enabled" {
				return nil, fmt.Errorf("plugin '%s' is not enabled (current status: %s)", pluginID, p.Status)
			}
		} else if p.Status != "enabled" {
			return nil, fmt.Errorf("plugin '%s' is not enabled (current status: %s)", pluginID, p.Status)
		}
	}

	var grantedPerms []string
	_ = json.Unmarshal([]byte(p.GrantedPermissions), &grantedPerms)
	hasPerm := false
	for _, perm := range grantedPerms {
		if perm == "storage:secrets" {
			hasPerm = true
			break
		}
	}
	if !hasPerm {
		return nil, fmt.Errorf("plugin '%s' lacks mandatory permission 'storage:secrets'", pluginID)
	}
	return &p, nil
}

// PutPluginSecret encrypts a secret using Kraken's AES-256-GCM master key and stores it
// scoped strictly to (pluginID, name, userID). Never returns the plaintext value.
func (m *Manager) PutPluginSecret(
	ctx context.Context,
	pluginID string,
	req models.PutPluginSecretRequest,
	userID uint,
	username string,
) (*models.PluginSecretMetadata, error) {
	if _, err := m.loadPluginWithSecretsPermission(pluginID, userID); err != nil {
		return nil, err
	}

	name, err := validatePluginSecretName(req.Name)
	if err != nil {
		return nil, err
	}
	if req.Value == "" {
		return nil, errors.New("secret value cannot be empty")
	}

	encryptedVal, err := krakencrypto.Encrypt(req.Value)
	if err != nil {
		return nil, fmt.Errorf("failed to encrypt secret: %w", err)
	}

	contentType := strings.TrimSpace(req.ContentType)
	if contentType == "" {
		contentType = "password"
	}
	description := strings.TrimSpace(req.Description)
	if len(description) > 255 {
		description = description[:255]
	}

	now := time.Now().UTC()
	var sec models.PluginSecret
	err = m.db.Where("plugin_id = ? AND name = ? AND user_id = ?", pluginID, name, userID).First(&sec).Error
	if err != nil {
		sec = models.PluginSecret{
			PluginID:       pluginID,
			Name:           name,
			EncryptedValue: encryptedVal,
			ContentType:    contentType,
			Description:    description,
			UserID:         userID,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if createErr := m.db.Create(&sec).Error; createErr != nil {
			return nil, fmt.Errorf("failed to store plugin secret: %w", createErr)
		}
	} else {
		updates := map[string]interface{}{
			"encrypted_value": encryptedVal,
			"content_type":    contentType,
			"description":     description,
			"updated_at":      now,
		}
		if updErr := m.db.Model(&sec).Updates(updates).Error; updErr != nil {
			return nil, fmt.Errorf("failed to update plugin secret: %w", updErr)
		}
		sec.ContentType = contentType
		sec.Description = description
		sec.UpdatedAt = now
	}

	audit.Log(m.db, userID, username, "PLUGIN_SECRET_SET", "plugin_secret",
		fmt.Sprintf("%s/%s", pluginID, name),
		fmt.Sprintf("Stored encrypted secret '%s' for plugin '%s'", name, pluginID), "SUCCESS")

	return &models.PluginSecretMetadata{
		Name:        sec.Name,
		ContentType: sec.ContentType,
		Description: sec.Description,
		CreatedAt:   sec.CreatedAt,
		UpdatedAt:   sec.UpdatedAt,
	}, nil
}

// ListPluginSecrets returns metadata (never plaintext) for all secrets scoped to (pluginID, userID).
func (m *Manager) ListPluginSecrets(
	ctx context.Context,
	pluginID string,
	userID uint,
) (*models.ListPluginSecretsResponse, error) {
	if _, err := m.loadPluginWithSecretsPermission(pluginID, userID); err != nil {
		return nil, err
	}

	var rows []models.PluginSecret
	if err := m.db.Where("plugin_id = ? AND user_id = ?", pluginID, userID).Order("name asc").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to list plugin secrets: %w", err)
	}

	items := make([]models.PluginSecretMetadata, 0, len(rows))
	for _, r := range rows {
		items = append(items, models.PluginSecretMetadata{
			Name:        r.Name,
			ContentType: r.ContentType,
			Description: r.Description,
			CreatedAt:   r.CreatedAt,
			UpdatedAt:   r.UpdatedAt,
		})
	}
	return &models.ListPluginSecretsResponse{Secrets: items}, nil
}

// HasPluginSecret checks whether a named secret exists for (pluginID, userID) without exposing its value.
func (m *Manager) HasPluginSecret(
	ctx context.Context,
	pluginID string,
	name string,
	userID uint,
) (bool, error) {
	if _, err := m.loadPluginWithSecretsPermission(pluginID, userID); err != nil {
		return false, err
	}

	cleanName, err := validatePluginSecretName(name)
	if err != nil {
		return false, err
	}

	var count int64
	if err := m.db.Model(&models.PluginSecret{}).
		Where("plugin_id = ? AND name = ? AND user_id = ?", pluginID, cleanName, userID).
		Count(&count).Error; err != nil {
		return false, fmt.Errorf("failed to check plugin secret: %w", err)
	}
	return count > 0, nil
}

// DeletePluginSecret removes a stored secret scoped to (pluginID, name, userID).
func (m *Manager) DeletePluginSecret(
	ctx context.Context,
	pluginID string,
	name string,
	userID uint,
	username string,
) error {
	if _, err := m.loadPluginWithSecretsPermission(pluginID, userID); err != nil {
		return err
	}

	cleanName, err := validatePluginSecretName(name)
	if err != nil {
		return err
	}

	res := m.db.Where("plugin_id = ? AND name = ? AND user_id = ?", pluginID, cleanName, userID).Delete(&models.PluginSecret{})
	if res.Error != nil {
		return fmt.Errorf("failed to delete plugin secret: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("secret '%s' not found", cleanName)
	}

	audit.Log(m.db, userID, username, "PLUGIN_SECRET_DELETE", "plugin_secret",
		fmt.Sprintf("%s/%s", pluginID, cleanName),
		fmt.Sprintf("Deleted encrypted secret '%s' for plugin '%s'", cleanName, pluginID), "SUCCESS")

	return nil
}

// GetPluginSecretValue decrypts and returns a secret's plaintext strictly for server-side JIT use
// (e.g., container sidecar payload injection or WASM host import). Never expose directly over HTTP.
func (m *Manager) GetPluginSecretValue(pluginID string, name string, userID uint) (string, error) {
	if m.db == nil {
		return "", errors.New("database not initialized")
	}
	cleanName, err := validatePluginSecretName(name)
	if err != nil {
		return "", err
	}

	var sec models.PluginSecret
	if err := m.db.Where("plugin_id = ? AND name = ? AND user_id = ?", pluginID, cleanName, userID).First(&sec).Error; err != nil {
		return "", fmt.Errorf("secret '%s' not found", cleanName)
	}

	plaintext, err := krakencrypto.Decrypt(sec.EncryptedValue)
	if err != nil {
		return "", fmt.Errorf("failed to decrypt secret '%s': %w", cleanName, err)
	}
	return plaintext, nil
}

// resolvePayloadSecrets walks a call payload and replaces "$secret:<name>" strings or
// {"$secret": "<name>"} objects with decrypted values scoped to (pluginID, userID).
// It returns a cloned structure without mutating the original payload.
func (m *Manager) resolvePayloadSecrets(pluginID string, payload interface{}, userID uint) (interface{}, error) {
	return m.resolvePayloadValue(pluginID, payload, userID, 0)
}

func (m *Manager) resolvePayloadValue(pluginID string, v interface{}, userID uint, depth int) (interface{}, error) {
	if v == nil {
		return nil, nil
	}
	if depth > maxSecretResolveDepth {
		return nil, errors.New("payload nesting depth exceeded during secret resolution")
	}

	switch val := v.(type) {
	case string:
		if strings.HasPrefix(val, pluginSecretRefPrefix) {
			secretName := strings.TrimPrefix(val, pluginSecretRefPrefix)
			return m.GetPluginSecretValue(pluginID, secretName, userID)
		}
		return val, nil

	case map[string]interface{}:
		if len(val) == 1 {
			if rawRef, ok := val["$secret"]; ok {
				if refStr, okStr := rawRef.(string); okStr {
					return m.GetPluginSecretValue(pluginID, refStr, userID)
				}
			}
		}
		cloned := make(map[string]interface{}, len(val))
		for k, elem := range val {
			resolvedElem, err := m.resolvePayloadValue(pluginID, elem, userID, depth+1)
			if err != nil {
				return nil, err
			}
			cloned[k] = resolvedElem
		}
		return cloned, nil

	case []interface{}:
		cloned := make([]interface{}, len(val))
		for i, elem := range val {
			resolvedElem, err := m.resolvePayloadValue(pluginID, elem, userID, depth+1)
			if err != nil {
				return nil, err
			}
			cloned[i] = resolvedElem
		}
		return cloned, nil

	default:
		return v, nil
	}
}

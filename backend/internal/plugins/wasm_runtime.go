package plugins

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"gorm.io/gorm"

	"github.com/kraken/admin-tool/backend/internal/auth"
	krakencrypto "github.com/kraken/admin-tool/backend/internal/crypto"
	"github.com/kraken/admin-tool/backend/internal/models"
)

// WasmHostBridge provides the services and permission checks available to a WASM plugin instance
type WasmHostBridge struct {
	PluginID          string
	UserID            uint
	Permissions       map[string]bool
	DB                *gorm.DB
	ServiceProxy      func(ctx context.Context, action string, params json.RawMessage) (interface{}, error)
	OnKVSet           func(key, val string)
	GetMicrosoftToken func(ctx context.Context, scope string) (string, *models.MicrosoftSessionAccount, error)
}

// WasmRuntimeManager compiles and executes wasm binaries securely
type WasmRuntimeManager struct {
	mu          sync.RWMutex
	compiledMod map[string]wasmCompiledEntry
	runtime     wazero.Runtime
}

type wasmCompiledEntry struct {
	mod     wazero.CompiledModule
	modTime time.Time
	size    int64
}

type wasmBridgeContextKey struct{}

func getBridgeFromContext(ctx context.Context) *WasmHostBridge {
	if b, ok := ctx.Value(wasmBridgeContextKey{}).(*WasmHostBridge); ok {
		return b
	}
	return nil
}

func NewWasmRuntimeManager(ctx context.Context) *WasmRuntimeManager {
	r := wazero.NewRuntime(ctx)
	wasi_snapshot_preview1.MustInstantiate(ctx, r)

	_, _ = r.NewHostModuleBuilder("kraken").
		NewFunctionBuilder().
		WithFunc(func(ctx context.Context, mod api.Module, ptr, size uint32) {
			bridge := getBridgeFromContext(ctx)
			if bridge == nil {
				return
			}
			msgBytes, ok := mod.Memory().Read(ptr, size)
			if ok {
				log.Printf("[PLUGIN:%s] %s", bridge.PluginID, string(msgBytes))
			}
		}).
		Export("kraken_log").
		NewFunctionBuilder().
		WithFunc(func(ctx context.Context, mod api.Module, keyPtr, keyLen, outPtr, maxOutLen uint32) uint32 {
			bridge := getBridgeFromContext(ctx)
			if bridge == nil || !bridge.Permissions["storage:kv"] || bridge.DB == nil {
				return 0
			}
			keyBytes, ok := mod.Memory().Read(keyPtr, keyLen)
			if !ok {
				return 0
			}
			var kv models.PluginKVStore
			q := bridge.DB.Where("plugin_id = ? AND key = ? AND user_id = ?", bridge.PluginID, string(keyBytes), bridge.UserID)
			if err := q.First(&kv).Error; err != nil {
				// Fallback: if not found under specific user_id, check user_id = 0 (global)
				if bridge.UserID > 0 {
					if errGlobal := bridge.DB.Where("plugin_id = ? AND key = ? AND user_id = 0", bridge.PluginID, string(keyBytes)).First(&kv).Error; errGlobal == nil {
						goto writeVal
					}
				} else {
					// If bridge.UserID == 0, search for any configured user instance of this key
					if errUser := bridge.DB.Where("plugin_id = ? AND key = ?", bridge.PluginID, string(keyBytes)).Order("user_id asc").First(&kv).Error; errUser == nil {
						goto writeVal
					}
				}
				return 0
			}
writeVal:
			valBytes := []byte(kv.Value)
			if uint32(len(valBytes)) > maxOutLen {
				valBytes = valBytes[:maxOutLen]
			}
			mod.Memory().Write(outPtr, valBytes)
			return uint32(len(valBytes))
		}).
		Export("kraken_kv_get").
		NewFunctionBuilder().
		WithFunc(func(ctx context.Context, mod api.Module, keyPtr, keyLen, valPtr, valLen uint32) uint32 {
			bridge := getBridgeFromContext(ctx)
			if bridge == nil || !bridge.Permissions["storage:kv"] || bridge.DB == nil {
				return 1 // error: permission denied
			}
			kBytes, ok1 := mod.Memory().Read(keyPtr, keyLen)
			vBytes, ok2 := mod.Memory().Read(valPtr, valLen)
			if !ok1 || !ok2 {
				return 2 // memory read error
			}
			key := string(kBytes)
			val := string(vBytes)

			var kv models.PluginKVStore
			q := bridge.DB.Where("plugin_id = ? AND key = ?", bridge.PluginID, key)
			if bridge.UserID > 0 {
				q = q.Where("user_id = ?", bridge.UserID)
			} else {
				q = q.Where("user_id = 0")
			}
			err := q.First(&kv).Error
			if err != nil {
				kv = models.PluginKVStore{
					PluginID:  bridge.PluginID,
					Key:       key,
					Value:     val,
					UserID:    bridge.UserID,
					UpdatedAt: time.Now(),
				}
				bridge.DB.Create(&kv)
			} else {
				bridge.DB.Model(&kv).Updates(map[string]interface{}{
					"value":      val,
					"updated_at": time.Now(),
				})
			}
			if bridge.OnKVSet != nil {
				bridge.OnKVSet(key, val)
			}
			return 0 // success
		}).
		Export("kraken_kv_set").
		NewFunctionBuilder().
		WithFunc(func(ctx context.Context, mod api.Module, scopePtr, scopeLen, outPtr, maxOutLen uint32) uint32 {
			bridge := getBridgeFromContext(ctx)
			if bridge == nil || bridge.GetMicrosoftToken == nil {
				return 0
			}
			if !bridge.Permissions["credentials:resolve"] && !bridge.Permissions["credentials:manage"] {
				return 0
			}
			sBytes, ok := mod.Memory().Read(scopePtr, scopeLen)
			if !ok {
				return 0
			}
			scope := string(sBytes)

			callCtx := ctx
			if auth.GetUserFromContext(callCtx) == nil && bridge.UserID > 0 {
				callCtx = auth.WithUserContext(callCtx, &auth.Claims{
					UserID: bridge.UserID,
				})
			}

			token, account, err := bridge.GetMicrosoftToken(callCtx, scope)
			if err != nil || token == "" {
				return 0
			}

			respData, err := json.Marshal(map[string]interface{}{
				"access_token": token,
				"account":      account,
			})
			if err != nil || uint32(len(respData)) > maxOutLen {
				return 0
			}

			if !mod.Memory().Write(outPtr, respData) {
				return 0
			}
			return uint32(len(respData))
		}).
		Export("kraken_auth_get_token").
		NewFunctionBuilder().
		WithFunc(func(ctx context.Context, mod api.Module, namePtr, nameLen, outPtr, maxOutLen uint32) uint32 {
			bridge := getBridgeFromContext(ctx)
			if bridge == nil || !bridge.Permissions["storage:secrets"] || bridge.DB == nil {
				return 0
			}
			nameBytes, ok := mod.Memory().Read(namePtr, nameLen)
			if !ok {
				return 0
			}
			cleanName, err := validatePluginSecretName(string(nameBytes))
			if err != nil {
				return 0
			}
			var sec models.PluginSecret
			if err := bridge.DB.Where("plugin_id = ? AND name = ? AND user_id = ?", bridge.PluginID, cleanName, bridge.UserID).First(&sec).Error; err != nil {
				return 0
			}
			plaintext, err := krakencrypto.Decrypt(sec.EncryptedValue)
			if err != nil {
				return 0
			}
			valBytes := []byte(plaintext)
			if uint32(len(valBytes)) > maxOutLen {
				valBytes = valBytes[:maxOutLen]
			}
			if !mod.Memory().Write(outPtr, valBytes) {
				return 0
			}
			return uint32(len(valBytes))
		}).
		Export("kraken_secret_get").
		NewFunctionBuilder().
		WithFunc(func(ctx context.Context, mod api.Module, namePtr, nameLen, valPtr, valLen uint32) uint32 {
			bridge := getBridgeFromContext(ctx)
			if bridge == nil || !bridge.Permissions["storage:secrets"] || bridge.DB == nil {
				return 1 // permission denied
			}
			nBytes, ok1 := mod.Memory().Read(namePtr, nameLen)
			vBytes, ok2 := mod.Memory().Read(valPtr, valLen)
			if !ok1 || !ok2 {
				return 2 // memory read error
			}
			cleanName, err := validatePluginSecretName(string(nBytes))
			if err != nil || len(vBytes) == 0 {
				return 3 // invalid input
			}
			encVal, err := krakencrypto.Encrypt(string(vBytes))
			if err != nil {
				return 4 // encryption error
			}
			now := time.Now().UTC()
			var sec models.PluginSecret
			err = bridge.DB.Where("plugin_id = ? AND name = ? AND user_id = ?", bridge.PluginID, cleanName, bridge.UserID).First(&sec).Error
			if err != nil {
				sec = models.PluginSecret{
					PluginID:       bridge.PluginID,
					Name:           cleanName,
					EncryptedValue: encVal,
					ContentType:    "password",
					UserID:         bridge.UserID,
					CreatedAt:      now,
					UpdatedAt:      now,
				}
				if bridge.DB.Create(&sec).Error != nil {
					return 5
				}
			} else {
				if bridge.DB.Model(&sec).Updates(map[string]interface{}{
					"encrypted_value": encVal,
					"updated_at":      now,
				}).Error != nil {
					return 5
				}
			}
			return 0
		}).
		Export("kraken_secret_set").
		NewFunctionBuilder().
		WithFunc(func(ctx context.Context, mod api.Module, namePtr, nameLen uint32) uint32 {
			bridge := getBridgeFromContext(ctx)
			if bridge == nil || !bridge.Permissions["storage:secrets"] || bridge.DB == nil {
				return 1
			}
			nBytes, ok := mod.Memory().Read(namePtr, nameLen)
			if !ok {
				return 2
			}
			cleanName, err := validatePluginSecretName(string(nBytes))
			if err != nil {
				return 3
			}
			if bridge.DB.Where("plugin_id = ? AND name = ? AND user_id = ?", bridge.PluginID, cleanName, bridge.UserID).Delete(&models.PluginSecret{}).Error != nil {
				return 5
			}
			return 0
		}).
		Export("kraken_secret_delete").
		Instantiate(ctx)

	return &WasmRuntimeManager{
		compiledMod: make(map[string]wasmCompiledEntry),
		runtime:     r,
	}
}

func (m *WasmRuntimeManager) Close(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runtime.Close(ctx)
}

// Execute invokes an action on a WASM plugin module with strict timeouts and memory isolation
func (m *WasmRuntimeManager) Execute(
	ctx context.Context,
	wasmPath string,
	action string,
	payload interface{},
	bridge *WasmHostBridge,
) (interface{}, error) {
	fi, err := os.Stat(wasmPath)
	if err != nil {
		return nil, fmt.Errorf("wasm entrypoint file not found: %w", err)
	}

	wasmBytes, err := os.ReadFile(wasmPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read wasm binary: %w", err)
	}

	execCtx, cancel := context.WithTimeout(context.WithValue(ctx, wasmBridgeContextKey{}, bridge), 15*time.Second)
	defer cancel()

	// Compile or get cached module (auto-recompiles if file on disk was modified)
	m.mu.Lock()
	cached, exists := m.compiledMod[wasmPath]
	var compiled wazero.CompiledModule
	if !exists || !cached.modTime.Equal(fi.ModTime()) || cached.size != fi.Size() {
		var cErr error
		compiled, cErr = m.runtime.CompileModule(execCtx, wasmBytes)
		if cErr != nil {
			m.mu.Unlock()
			return nil, fmt.Errorf("failed to compile wasm module: %w", cErr)
		}
		m.compiledMod[wasmPath] = wasmCompiledEntry{
			mod:     compiled,
			modTime: fi.ModTime(),
			size:    fi.Size(),
		}
	} else {
		compiled = cached.mod
	}
	m.mu.Unlock()

	// Prepare payload bytes
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		payloadBytes = []byte("{}")
	}

	requestObj := map[string]interface{}{
		"action":    action,
		"payload":   json.RawMessage(payloadBytes),
		"plugin_id": bridge.PluginID,
	}
	reqData, _ := json.Marshal(requestObj)

	var stdoutBuf bytes.Buffer
	var stderrBuf bytes.Buffer

	modConfig := wazero.NewModuleConfig().
		WithName(fmt.Sprintf("%s-%d", bridge.PluginID, time.Now().UnixNano())).
		WithSysWalltime().
		WithSysNanotime().
		WithRandSource(rand.Reader).
		WithStdin(bytes.NewReader(reqData)).
		WithStdout(&stdoutBuf).
		WithStderr(&stderrBuf).
		WithArgs("plugin", action).
		WithEnv("PLUGIN_ID", bridge.PluginID).
		WithEnv("ACTION", action)

	instance, err := m.runtime.InstantiateModule(execCtx, compiled, modConfig)
	if err != nil {
		if stderrBuf.Len() > 0 {
			return nil, fmt.Errorf("wasm execution failed: %s (%w)", stderrBuf.String(), err)
		}
		return nil, fmt.Errorf("failed to instantiate wasm module: %w", err)
	}
	defer instance.Close(execCtx)

	// Check if handle_request function is exported directly
	handleFn := instance.ExportedFunction("handle_request")
	if handleFn != nil {
		// Module uses in-memory exported function
		mallocFn := instance.ExportedFunction("malloc")
		if mallocFn != nil {
			allocRes, aErr := mallocFn.Call(execCtx, uint64(len(reqData)))
			if aErr == nil && len(allocRes) > 0 {
				inPtr := uint32(allocRes[0])
				instance.Memory().Write(inPtr, reqData)

				outBufSize := uint32(64 * 1024) // 64 KB max return buffer
				outAlloc, oErr := mallocFn.Call(execCtx, uint64(outBufSize))
				if oErr == nil && len(outAlloc) > 0 {
					outPtr := uint32(outAlloc[0])
					callRes, cErr := handleFn.Call(execCtx, uint64(inPtr), uint64(len(reqData)), uint64(outPtr), uint64(outBufSize))
					if cErr == nil && len(callRes) > 0 {
						writtenLen := uint32(callRes[0])
						if writtenLen > 0 {
							outBytes, ok := instance.Memory().Read(outPtr, writtenLen)
							if ok {
								var parsed interface{}
								if err := json.Unmarshal(outBytes, &parsed); err == nil {
									return parsed, nil
								}
								return string(outBytes), nil
							}
						}
					}
				}
			}
		}
	}

	// Read result from stdout
	output := stdoutBuf.Bytes()
	if len(output) == 0 {
		if stderrBuf.Len() > 0 {
			return nil, fmt.Errorf("plugin error: %s", stderrBuf.String())
		}
		return map[string]interface{}{"status": "ok"}, nil
	}

	var parsedResult interface{}
	if err := json.Unmarshal(output, &parsedResult); err == nil {
		return parsedResult, nil
	}

	return string(output), nil
}

// InvalidateCache clears the compiled WASM cache for a plugin path or all if empty
func (m *WasmRuntimeManager) InvalidateCache(wasmPath string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if wasmPath == "" {
		m.compiledMod = make(map[string]wasmCompiledEntry)
		return
	}
	clean := filepath.Clean(wasmPath)
	delete(m.compiledMod, clean)
	delete(m.compiledMod, wasmPath)
}

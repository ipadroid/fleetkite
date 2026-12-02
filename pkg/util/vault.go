package util

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"

	"golang.org/x/crypto/pbkdf2"
)

const (
	VaultPassEnv    = "FLEETKITE_VAULT_PASS"
	VaultPrefix     = "$FLEETKITEVAULT$"
	CurrentVersion  = "v2"
	vaultIterations = 100000
)

var vaultPasswordOverride atomic.Pointer[string]

// SetVaultPasswordOverride sets the desktop process's Vault password. An empty
// value restores the environment fallback. The override is not inherited by subprocesses.
func SetVaultPasswordOverride(password string) {
	if password == "" {
		vaultPasswordOverride.Store(nil)
		return
	}
	vaultPasswordOverride.Store(&password)
}

func VaultPassword() string {
	if password := vaultPasswordOverride.Load(); password != nil {
		return *password
	}
	return os.Getenv(VaultPassEnv)
}

// VaultData represents the encrypted data structure with metadata
type VaultData struct {
	Version    string `json:"v"`
	Salt       []byte `json:"s"`
	Iterations int    `json:"i"`
	Ciphertext []byte `json:"c"`
	Nonce      []byte `json:"n"`
}

// deriveKey generates a 32-byte key from a password with unique salt
func deriveKey(password string, salt []byte, iterations int) []byte {
	return pbkdf2.Key([]byte(password), salt, iterations, 32, sha256.New)
}

// Encrypt encrypts a string with enhanced security (unique salt, higher iterations)
func Encrypt(plainText, password string) (string, error) {
	if password == "" {
		return "", errors.New("vault password is empty")
	}

	// Generate unique salt for each encryption
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", fmt.Errorf("failed to generate salt: %w", err)
	}

	// Use higher iteration count for better security
	iterations := vaultIterations

	key := deriveKey(password, salt, iterations)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}

	cipherText := gcm.Seal(nonce, nonce, []byte(plainText), nil)

	// Create structured vault data
	vaultData := VaultData{
		Version:    CurrentVersion,
		Salt:       salt,
		Iterations: iterations,
		Ciphertext: cipherText,
		Nonce:      nonce,
	}

	// Encode as JSON for portability
	jsonData, err := json.Marshal(vaultData)
	if err != nil {
		return "", fmt.Errorf("failed to marshal vault data: %w", err)
	}

	return VaultPrefix + base64.StdEncoding.EncodeToString(jsonData), nil
}

// Decrypt decrypts a vault-prefixed string with enhanced security
func Decrypt(cipherText, password string) (string, error) {
	payload, ok := strings.CutPrefix(cipherText, VaultPrefix)
	if !ok {
		return cipherText, nil
	}

	if password == "" {
		return "", fmt.Errorf("vault password is empty (set %s)", VaultPassEnv)
	}

	// Try to decode as JSON (new format)
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", fmt.Errorf("invalid vault encoding: %w", err)
	}

	var vaultData VaultData
	if err := json.Unmarshal(data, &vaultData); err != nil {
		return "", fmt.Errorf("decode Vault payload: %w", err)
	}
	if vaultData.Version != CurrentVersion || len(vaultData.Salt) != 16 || vaultData.Iterations != vaultIterations {
		return "", errors.New("unsupported Vault format or key derivation parameters")
	}
	return decryptV2(vaultData, password)
}

// decryptV2 decrypts using the new secure format
func decryptV2(vaultData VaultData, password string) (string, error) {
	key := deriveKey(password, vaultData.Salt, vaultData.Iterations)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	// Extract nonce from ciphertext (first nonceSize bytes)
	nonceSize := gcm.NonceSize()
	if len(vaultData.Ciphertext) < nonceSize {
		return "", errors.New("ciphertext too short")
	}

	nonce := vaultData.Ciphertext[:nonceSize]
	encryptedPayload := vaultData.Ciphertext[nonceSize:]

	plainText, err := gcm.Open(nil, nonce, encryptedPayload, nil)
	if err != nil {
		return "", fmt.Errorf("decryption failed (wrong password?): %w", err)
	}

	return string(plainText), nil
}

// IsVaultValue checks if a string is a vault-encrypted value
func IsVaultValue(value string) bool {
	return strings.HasPrefix(value, VaultPrefix)
}

// ReEncrypt re-encrypts a vault value with a new password (useful for rotation)
func ReEncrypt(oldCipherText, oldPassword, newPassword string) (string, error) {
	plainText, err := Decrypt(oldCipherText, oldPassword)
	if err != nil {
		return "", fmt.Errorf("failed to decrypt with old password: %w", err)
	}

	return Encrypt(plainText, newPassword)
}

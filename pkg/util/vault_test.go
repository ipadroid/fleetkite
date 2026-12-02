package util

import (
	"strings"
	"testing"
)

func TestEncryptDecrypt(t *testing.T) {
	password := "test_password_123"
	plainText := "This is a secret message"

	// Encrypt
	cipherText, err := Encrypt(plainText, password)
	if err != nil {
		t.Fatalf("Encryption failed: %v", err)
	}

	// Verify it's vault-prefixed
	if !strings.HasPrefix(cipherText, VaultPrefix) {
		t.Errorf("CipherText should have vault prefix")
	}

	// Decrypt
	decrypted, err := Decrypt(cipherText, password)
	if err != nil {
		t.Fatalf("Decryption failed: %v", err)
	}

	if decrypted != plainText {
		t.Errorf("Decrypted text doesn't match original. Expected '%s', got '%s'", plainText, decrypted)
	}
}

func TestEncryptDecrypt_V2Format(t *testing.T) {
	password := "secure_password"
	plainText := "Sensitive data"

	cipherText, err := Encrypt(plainText, password)
	if err != nil {
		t.Fatalf("Encryption failed: %v", err)
	}

	// Verify it uses V2 format
	if !strings.HasPrefix(cipherText, VaultPrefix) {
		t.Errorf("Should have vault prefix")
	}

	// Decrypt with correct password
	decrypted, err := Decrypt(cipherText, password)
	if err != nil {
		t.Fatalf("Decryption failed: %v", err)
	}

	if decrypted != plainText {
		t.Errorf("V2 decryption failed")
	}
}

func TestEncryptDecrypt_WrongPassword(t *testing.T) {
	password := "correct_password"
	wrongPassword := "wrong_password"
	plainText := "secret"

	cipherText, err := Encrypt(plainText, password)
	if err != nil {
		t.Fatalf("Encryption failed: %v", err)
	}

	// Try to decrypt with wrong password
	_, err = Decrypt(cipherText, wrongPassword)
	if err == nil {
		t.Errorf("Decryption with wrong password should fail")
	}

	if !strings.Contains(err.Error(), "wrong password") {
		t.Errorf("Error should mention wrong password")
	}
}

func TestEncrypt_EmptyPassword(t *testing.T) {
	_, err := Encrypt("test", "")
	if err == nil {
		t.Errorf("Encryption with empty password should fail")
	}

	if !strings.Contains(err.Error(), "empty") {
		t.Errorf("Error should mention empty password")
	}
}

func TestDecrypt_EmptyPassword(t *testing.T) {
	_, err := Decrypt("$FLEETKITEVAULT$abc123", "")
	if err == nil {
		t.Errorf("Decryption with empty password should fail")
	}

	if !strings.Contains(err.Error(), "empty") {
		t.Errorf("Error should mention empty password")
	}
}

func TestDecrypt_NonVaultValue(t *testing.T) {
	// Non-vault values should be returned as-is
	result, err := Decrypt("plain_text", "any_password")
	if err != nil {
		t.Errorf("Non-vault value should not error")
	}
	if result != "plain_text" {
		t.Errorf("Non-vault value should be returned unchanged")
	}
}

func TestEncrypt_SaltUniqueness(t *testing.T) {
	password := "password"
	plainText := "data"

	// Encrypt same data twice
	cipher1, _ := Encrypt(plainText, password)
	cipher2, _ := Encrypt(plainText, password)

	// Should produce different ciphertexts due to unique salt
	if cipher1 == cipher2 {
		t.Errorf("Same plaintext should produce different ciphertexts (unique salt)")
	}

	// But both should decrypt to the same value
	dec1, _ := Decrypt(cipher1, password)
	dec2, _ := Decrypt(cipher2, password)

	if dec1 != plainText || dec2 != plainText {
		t.Errorf("Both ciphertexts should decrypt to original")
	}
}

func TestReEncrypt(t *testing.T) {
	oldPassword := "old_pass"
	newPassword := "new_pass"
	plainText := "secret_data"

	// Create old vault
	oldCipher, err := Encrypt(plainText, oldPassword)
	if err != nil {
		t.Fatalf("Failed to create old vault: %v", err)
	}

	// Re-encrypt with new password
	newCipher, err := ReEncrypt(oldCipher, oldPassword, newPassword)
	if err != nil {
		t.Fatalf("Re-encryption failed: %v", err)
	}

	// Verify new cipher works with new password
	decrypted, err := Decrypt(newCipher, newPassword)
	if err != nil {
		t.Fatalf("Failed to decrypt with new password: %v", err)
	}

	if decrypted != plainText {
		t.Errorf("Re-encrypted data doesn't match. Expected '%s', got '%s'", plainText, decrypted)
	}

	// Verify old password no longer works
	_, err = Decrypt(newCipher, oldPassword)
	if err == nil {
		t.Errorf("Old password should not work after re-encryption")
	}
}

func TestReEncrypt_WrongOldPassword(t *testing.T) {
	plainText := "secret"
	correctOldPass := "correct"
	wrongOldPass := "wrong"
	newPass := "new"

	cipher, _ := Encrypt(plainText, correctOldPass)

	_, err := ReEncrypt(cipher, wrongOldPass, newPass)
	if err == nil {
		t.Errorf("Should fail with wrong old password")
	}
}

func TestIsVaultValue(t *testing.T) {
	tests := []struct {
		name     string
		value    string
		expected bool
	}{
		{"Valid vault value", "$FLEETKITEVAULT$abc123", true},
		{"Vault v2", "$FLEETKITEVAULT$eyJ2IjoidjIiLCJzIjoi", true},
		{"Plain text", "plain_value", false},
		{"Empty string", "", false},
		{"Partial prefix", "FLEETKITEVAULT$abc", false},
		{"Similar prefix", "$FLEETKITE$abc", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsVaultValue(tt.value)
			if result != tt.expected {
				t.Errorf("IsVaultValue(%q) = %v, expected %v", tt.value, result, tt.expected)
			}
		})
	}
}

func TestEncryptDecrypt_LargeData(t *testing.T) {
	password := "password"
	// Create a large plaintext
	largeText := strings.Repeat("This is a test line. ", 1000)

	cipherText, err := Encrypt(largeText, password)
	if err != nil {
		t.Fatalf("Failed to encrypt large data: %v", err)
	}

	decrypted, err := Decrypt(cipherText, password)
	if err != nil {
		t.Fatalf("Failed to decrypt large data: %v", err)
	}

	if decrypted != largeText {
		t.Errorf("Large data decryption failed")
	}
}

func TestEncryptDecrypt_SpecialCharacters(t *testing.T) {
	password := "p@ssw0rd!#$"
	specialText := "Special chars: @#$%^&*()_+{}|:\"<>?`-=[]\\;',./"

	cipherText, err := Encrypt(specialText, password)
	if err != nil {
		t.Fatalf("Failed to encrypt special chars: %v", err)
	}

	decrypted, err := Decrypt(cipherText, password)
	if err != nil {
		t.Fatalf("Failed to decrypt special chars: %v", err)
	}

	if decrypted != specialText {
		t.Errorf("Special characters not preserved")
	}
}

func TestVaultDataStructure(t *testing.T) {
	// Test that VaultData structure is properly marshaled/unmarshaled
	password := "password"
	plainText := "test"

	cipherText, err := Encrypt(plainText, password)
	if err != nil {
		t.Fatalf("Encryption failed: %v", err)
	}

	// Verify structure by decrypting
	decrypted, err := Decrypt(cipherText, password)
	if err != nil {
		t.Fatalf("Decryption failed: %v", err)
	}

	if decrypted != plainText {
		t.Errorf("Vault data structure test failed")
	}
}

func TestEncryptDecrypt_EmptyString(t *testing.T) {
	password := "password"
	plainText := ""

	cipherText, err := Encrypt(plainText, password)
	if err != nil {
		t.Fatalf("Failed to encrypt empty string: %v", err)
	}

	decrypted, err := Decrypt(cipherText, password)
	if err != nil {
		t.Fatalf("Failed to decrypt empty string: %v", err)
	}

	if decrypted != plainText {
		t.Errorf("Empty string not handled correctly")
	}
}

func TestEncryptDecrypt_Unicode(t *testing.T) {
	password := "密码123"
	plainText := "Hello 世界 🌍"

	cipherText, err := Encrypt(plainText, password)
	if err != nil {
		t.Fatalf("Failed to encrypt unicode: %v", err)
	}

	decrypted, err := Decrypt(cipherText, password)
	if err != nil {
		t.Fatalf("Failed to decrypt unicode: %v", err)
	}

	if decrypted != plainText {
		t.Errorf("Unicode not preserved. Expected '%s', got '%s'", plainText, decrypted)
	}
}

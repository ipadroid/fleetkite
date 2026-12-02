package extension

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	SignatureName         = "signature.json"
	SignatureVersion      = 1
	SignatureAlgorithm    = "ed25519"
	signatureDomainPrefix = "FleetKite plugin signature v1\n"
	maxSignature          = 4096
	maxSigningKeyBytes    = 64 << 10
)

// SignatureEnvelope 描述插件根目录可选 signature.json 的严格结构。
type SignatureEnvelope struct {
	Version   int    `json:"version"`
	Algorithm string `json:"algorithm,omitempty"`
	PublicKey string `json:"publicKey"`
	Signature string `json:"signature"`
}

// PublisherFingerprint 返回 Ed25519 公钥的 SHA-256 小写十六进制指纹。
func PublisherFingerprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])
}

// GenerateSigningKeypair 生成一对本地 Ed25519 插件签名密钥。
func GenerateSigningKeypair() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(rand.Reader)
}

// EncodePrivateKeyPEM 将 Ed25519 私钥编码为 PKCS#8 PEM。
func EncodePrivateKeyPEM(priv ed25519.PrivateKey) ([]byte, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("invalid Ed25519 private key size")
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("marshal Ed25519 private key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// EncodePublicKeyPEM 将 Ed25519 公钥编码为 PKIX PEM。
func EncodePublicKeyPEM(pub ed25519.PublicKey) ([]byte, error) {
	if len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid Ed25519 public key size")
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, fmt.Errorf("marshal Ed25519 public key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), nil
}

// ParsePrivateKeyPEM 解析 PKCS#8 PEM 格式的 Ed25519 私钥，错误信息不回显密钥内容。
func ParsePrivateKeyPEM(data []byte) (ed25519.PrivateKey, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, fmt.Errorf("plugin signing key must be a single PKCS#8 PRIVATE KEY PEM block")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("invalid plugin signing private key")
	}
	priv, ok := parsed.(ed25519.PrivateKey)
	if !ok || len(priv) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("plugin signing key must be an Ed25519 private key")
	}
	return priv, nil
}

// ReadPrivateKeyFile 从本地文件读取 PKCS#8 PEM 格式的 Ed25519 私钥。
func ReadPrivateKeyFile(path string) (ed25519.PrivateKey, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxSigningKeyBytes {
		return nil, fmt.Errorf("invalid plugin signing key file %q", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := readMember(f, maxSigningKeyBytes)
	if err != nil {
		return nil, err
	}
	return ParsePrivateKeyPEM(data)
}

func computeFilesDigest(sortedNames []string, files map[string][]byte, exclude string) string {
	sum := sha256.New()
	for _, name := range sortedNames {
		if name == exclude {
			continue
		}
		fmt.Fprintf(sum, "%x %s\n", sha256.Sum256(files[name]), name)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func signatureVerificationMessage(unsignedDigest string) []byte {
	return []byte(signatureDomainPrefix + unsignedDigest + "\n")
}

func verifySignatureEnvelope(raw []byte, unsignedDigest string) (string, error) {
	if len(raw) == 0 || len(raw) > maxSignature {
		return "", fmt.Errorf("invalid %s size", SignatureName)
	}
	var env SignatureEnvelope
	if err := readJSONWithLimit(bytes.NewReader(raw), &env, maxSignature); err != nil {
		return "", fmt.Errorf("%s: %w", SignatureName, err)
	}
	var rawFields map[string]any
	if err := json.Unmarshal(raw, &rawFields); err != nil {
		return "", fmt.Errorf("%s: %w", SignatureName, err)
	}
	for k, v := range rawFields {
		switch k {
		case "version", "algorithm", "publicKey", "signature":
		default:
			return "", fmt.Errorf("%s: unknown field %q", SignatureName, k)
		}
		if v == nil {
			return "", fmt.Errorf("%s: field %q must not be null", SignatureName, k)
		}
	}
	if env.Version != SignatureVersion {
		return "", fmt.Errorf("%s: unsupported version %d", SignatureName, env.Version)
	}
	if env.Algorithm != "" && env.Algorithm != SignatureAlgorithm {
		return "", fmt.Errorf("%s: unsupported algorithm %q", SignatureName, env.Algorithm)
	}
	pubBytes, err := decodeStrictStdBase64(env.PublicKey, ed25519.PublicKeySize, "publicKey")
	if err != nil {
		return "", fmt.Errorf("%s: %w", SignatureName, err)
	}
	sigBytes, err := decodeStrictStdBase64(env.Signature, ed25519.SignatureSize, "signature")
	if err != nil {
		return "", fmt.Errorf("%s: %w", SignatureName, err)
	}
	pub := ed25519.PublicKey(pubBytes)
	if !ed25519.Verify(pub, signatureVerificationMessage(unsignedDigest), sigBytes) {
		return "", fmt.Errorf("%s: signature verification failed", SignatureName)
	}
	return PublisherFingerprint(pub), nil
}

func decodeStrictStdBase64(encoded string, expectedLen int, field string) ([]byte, error) {
	if encoded == "" || strings.ContainsAny(encoded, "\r\n \t") {
		return nil, fmt.Errorf("invalid base64 %s", field)
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("invalid base64 %s: %w", field, err)
	}
	if len(decoded) != expectedLen || base64.StdEncoding.EncodeToString(decoded) != encoded {
		return nil, fmt.Errorf("invalid %s length or canonical encoding", field)
	}
	return decoded, nil
}

// SignSource 对给定目录或 ZIP 插件包生成签名信封并返回校验后的签名包与 signature.json 字节。
func SignSource(source Source, priv ed25519.PrivateKey) (VerifiedBundle, []byte, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return VerifiedBundle{}, nil, fmt.Errorf("invalid Ed25519 private key")
	}
	rawFiles, err := source.Files()
	if err != nil {
		return VerifiedBundle{}, nil, err
	}
	files := maps.Clone(rawFiles)
	delete(files, SignatureName)

	unsigned, err := verify(files)
	if err != nil {
		return VerifiedBundle{}, nil, err
	}

	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return VerifiedBundle{}, nil, fmt.Errorf("invalid Ed25519 public key")
	}
	sig := ed25519.Sign(priv, signatureVerificationMessage(unsigned.Digest))
	env := SignatureEnvelope{
		Version:   SignatureVersion,
		Algorithm: SignatureAlgorithm,
		PublicKey: base64.StdEncoding.EncodeToString(pub),
		Signature: base64.StdEncoding.EncodeToString(sig),
	}
	encoded, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return VerifiedBundle{}, nil, err
	}
	encoded = append(encoded, '\n')
	if len(encoded) > maxSignature {
		return VerifiedBundle{}, nil, fmt.Errorf("%s exceeds size limit", SignatureName)
	}

	files[SignatureName] = encoded
	signed, err := verify(files)
	if err != nil {
		return VerifiedBundle{}, nil, err
	}
	return signed, encoded, nil
}

// SignDirectory 对插件目录签名并原子写入 signature.json。
func SignDirectory(dir string, priv ed25519.PrivateKey) (VerifiedBundle, error) {
	bundle, envBytes, err := SignSource(Directory(dir), priv)
	if err != nil {
		return VerifiedBundle{}, err
	}
	dest := filepath.Join(dir, SignatureName)
	temp, err := os.CreateTemp(dir, ".fleetkite-signature-*")
	if err != nil {
		return VerifiedBundle{}, err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if _, err := temp.Write(envBytes); err != nil {
		temp.Close()
		return VerifiedBundle{}, err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return VerifiedBundle{}, err
	}
	if err := temp.Close(); err != nil {
		return VerifiedBundle{}, err
	}
	if err := os.Chmod(tempPath, 0644); err != nil {
		return VerifiedBundle{}, err
	}
	if err := os.Rename(tempPath, dest); err != nil {
		return VerifiedBundle{}, err
	}
	return bundle, nil
}

// WriteSignedArchive publishes a signed ZIP at a new path without overwriting files.
func WriteSignedArchive(source Source, archivePath string, priv ed25519.PrivateKey) (VerifiedBundle, error) {
	return writeSignedArchive(source, archivePath, priv, os.Link)
}

// SignArchive replaces the input ZIP with its signed copy.
func SignArchive(archivePath string, priv ed25519.PrivateKey) (VerifiedBundle, error) {
	return writeSignedArchive(Archive(archivePath), archivePath, priv, os.Rename)
}

func writeSignedArchive(source Source, archivePath string, priv ed25519.PrivateKey, publish func(string, string) error) (VerifiedBundle, error) {
	bundle, _, err := SignSource(source, priv)
	if err != nil {
		return VerifiedBundle{}, err
	}
	parent := filepath.Dir(archivePath)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return VerifiedBundle{}, err
	}
	temp, err := os.CreateTemp(parent, ".fleetkite-plugin-zip-*")
	if err != nil {
		return VerifiedBundle{}, err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)

	zw := zip.NewWriter(temp)
	names := make([]string, 0, len(bundle.files))
	for name := range bundle.files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			zw.Close()
			temp.Close()
			return VerifiedBundle{}, err
		}
		if _, err := w.Write(bundle.files[name]); err != nil {
			zw.Close()
			temp.Close()
			return VerifiedBundle{}, err
		}
	}
	if err := zw.Close(); err != nil {
		temp.Close()
		return VerifiedBundle{}, err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return VerifiedBundle{}, err
	}
	if err := temp.Close(); err != nil {
		return VerifiedBundle{}, err
	}
	if err := os.Chmod(tempPath, 0644); err != nil {
		return VerifiedBundle{}, err
	}
	if err := publish(tempPath, archivePath); err != nil {
		return VerifiedBundle{}, err
	}
	return bundle, nil
}

// WritePrivateKeyFile 以 0600 权限安全写出新的 PKCS#8 PEM 私钥，不覆盖既有文件。
func WritePrivateKeyFile(path string, priv ed25519.PrivateKey) error {
	pemBytes, err := EncodePrivateKeyPEM(priv)
	if err != nil {
		return err
	}
	return writeExclusiveFile(path, pemBytes, 0600)
}

// WritePublicKeyFile 写出新的 PKIX PEM 公钥，不覆盖既有文件。
func WritePublicKeyFile(path string, pub ed25519.PublicKey) error {
	pemBytes, err := EncodePublicKeyPEM(pub)
	if err != nil {
		return err
	}
	return writeExclusiveFile(path, pemBytes, 0644)
}

func writeExclusiveFile(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("refusing to overwrite existing file %q", path)
		}
		return err
	}
	_, writeErr := f.Write(data)
	if syncErr := f.Sync(); writeErr == nil {
		writeErr = syncErr
	}
	if closeErr := f.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		_ = os.Remove(path)
		return writeErr
	}
	return nil
}

func readJSONWithLimit(r io.Reader, target any, limit int) error {
	data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return err
	}
	if len(data) > limit {
		return fmt.Errorf("plugin metadata exceeds size limit")
	}
	if err := checkJSONKeys(json.NewDecoder(bytes.NewReader(data)), 0); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return fmt.Errorf("unexpected JSON after plugin metadata")
	}
	return nil
}

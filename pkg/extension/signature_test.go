package extension

import (
	"archive/zip"
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func copyPluginDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func buildZipFromFiles(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for name, data := range files {
		entry, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSignedBundleDirectoryAndZipConsistencyAndCacheReload(t *testing.T) {
	sample := filepath.Join("..", "..", "examples", "plugins", "service-status")
	unsignedBundle, err := Read(Directory(sample))
	if err != nil {
		t.Fatal(err)
	}
	if unsignedBundle.Publisher != "" {
		t.Fatalf("unsigned bundle unexpectedly reported publisher %q", unsignedBundle.Publisher)
	}

	pub, priv, err := GenerateSigningKeypair()
	if err != nil {
		t.Fatal(err)
	}
	expectedPublisher := PublisherFingerprint(pub)

	dir := t.TempDir()
	copyPluginDir(t, sample, dir)

	signedDirBundle, err := SignDirectory(dir, priv)
	if err != nil {
		t.Fatal(err)
	}
	if signedDirBundle.Publisher != expectedPublisher {
		t.Fatalf("expected publisher %s, got %s", expectedPublisher, signedDirBundle.Publisher)
	}
	if signedDirBundle.Digest == unsignedBundle.Digest {
		t.Fatal("signed bundle digest must include signature.json and differ from unsigned digest")
	}

	// 验证验签消息精确格式：FleetKite plugin signature v1\n<unsignedDigest>\n
	sigData, err := os.ReadFile(filepath.Join(dir, SignatureName))
	if err != nil {
		t.Fatal(err)
	}
	var env SignatureEnvelope
	if err := json.Unmarshal(sigData, &env); err != nil {
		t.Fatal(err)
	}
	sigBytes, err := base64.StdEncoding.Strict().DecodeString(env.Signature)
	if err != nil {
		t.Fatal(err)
	}
	expectedMessage := []byte("FleetKite plugin signature v1\n" + unsignedBundle.Digest + "\n")
	if !ed25519.Verify(pub, expectedMessage, sigBytes) {
		t.Fatal("signature did not verify against exact domain-prefixed unsigned digest")
	}

	// ZIP 与目录产出完全一致的 Digest 和 Publisher。
	zipPath := filepath.Join(t.TempDir(), "signed.zip")
	signedZipBundle, err := WriteSignedArchive(Directory(dir), zipPath, priv)
	if err != nil {
		t.Fatal(err)
	}
	if signedZipBundle.Digest != signedDirBundle.Digest || signedZipBundle.Publisher != expectedPublisher {
		t.Fatalf("dir/zip mismatch: dir=(%s,%s) zip=(%s,%s)", signedDirBundle.Digest, signedDirBundle.Publisher, signedZipBundle.Digest, signedZipBundle.Publisher)
	}

	if _, err := WriteSignedArchive(Directory(dir), zipPath, priv); err == nil {
		t.Fatal("explicit output unexpectedly overwrote an existing file")
	}
	reSigned, err := SignArchive(zipPath, priv)
	if err != nil || reSigned.Digest != signedZipBundle.Digest {
		t.Fatalf("in-place ZIP signing failed: %+v %v", reSigned, err)
	}

	// 安装后从缓存重新读取，保持 Digest 与 Publisher，同时不自动授权。
	store := Store(t.TempDir())
	installedZip, err := store.Install(Archive(zipPath))
	if err != nil {
		t.Fatal(err)
	}
	if installedZip.Digest != signedDirBundle.Digest || installedZip.Publisher != expectedPublisher {
		t.Fatalf("installed metadata mismatch: %+v", installedZip)
	}
	installedList, err := store.Installed()
	if err != nil || len(installedList) != 1 || installedList[0].Publisher != expectedPublisher || installedList[0].Digest != signedDirBundle.Digest {
		t.Fatalf("cache reload lost publisher or digest: %+v %v", installedList, err)
	}

	// 未授权时执行路径必须继续拒绝（不因存在有效签名而自动授权）。
	projectDir := t.TempDir()
	if err := PinProject(projectDir, installedZip); err != nil {
		t.Fatal(err)
	}
	lock, err := ReadLock(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Resolve(lock, false); err != nil {
		t.Fatalf("offline resolve should succeed: %v", err)
	}
	if _, err := store.Resolve(lock, true); err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("signed plugin must still require explicit local approval before execution, got: %v", err)
	}

	// 显式本地授权后可执行解析成功，且仍兼容同时安装未签名版本。
	if err := store.Approve(installedZip, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Resolve(lock, true); err != nil {
		t.Fatalf("approved signed plugin failed resolve: %v", err)
	}
	installedUnsigned, err := store.Install(Directory(sample))
	if err != nil {
		t.Fatal(err)
	}
	if installedUnsigned.Publisher != "" || installedUnsigned.Digest != unsignedBundle.Digest {
		t.Fatalf("unsigned compatibility broken: %+v", installedUnsigned)
	}
}

func TestInvalidAndTamperedSignaturesAlwaysRejected(t *testing.T) {
	sample := filepath.Join("..", "..", "examples", "plugins", "service-status")
	pub, priv, err := GenerateSigningKeypair()
	if err != nil {
		t.Fatal(err)
	}
	_, otherPriv, err := GenerateSigningKeypair()
	if err != nil {
		t.Fatal(err)
	}

	baseDir := t.TempDir()
	copyPluginDir(t, sample, baseDir)
	signed, err := SignDirectory(baseDir, priv)
	if err != nil {
		t.Fatal(err)
	}
	origSig := append([]byte(nil), signed.files[SignatureName]...)
	var origEnv SignatureEnvelope
	if err := json.Unmarshal(origSig, &origEnv); err != nil {
		t.Fatal(err)
	}

	// 1. 内容被篡改 -> 必须拒绝，不降级为未签名
	tamperedContent := t.TempDir()
	copyPluginDir(t, baseDir, tamperedContent)
	entryPath := filepath.Join(tamperedContent, signed.Manifest.Runtime.Entry)
	origEntry, _ := os.ReadFile(entryPath)
	if err := os.WriteFile(entryPath, append(origEntry, []byte("\n// tampered\n")...), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(Directory(tamperedContent)); err == nil {
		t.Fatal("tampered plugin content with signature.json was accepted")
	}

	// 2. 签名被篡改 / 换公钥 / 错误域前缀 / 畸形信封 -> 一律拒绝
	tamperedSig := []byte(origEnv.Signature)
	if tamperedSig[0] == 'A' {
		tamperedSig[0] = 'B'
	} else {
		tamperedSig[0] = 'A'
	}
	wrongDomain := ed25519.Sign(priv, []byte("wrong-prefix\n"+signed.Digest+"\n"))
	wrongKeySig := ed25519.Sign(otherPriv, signatureVerificationMessage(signed.Digest))

	urlSafePub := append([]byte(nil), pub...)
	urlSafePub[0] = 0xfb // 确保标准 Base64 与 URL-safe Base64 字符不同
	urlSafePub[1] = 0xff

	badEnvelopes := map[string][]byte{
		"corrupt json":         []byte(`{not-json`),
		"duplicate json key":   []byte(`{"version":1,"version":1,"publicKey":"` + origEnv.PublicKey + `","signature":"` + origEnv.Signature + `"}`),
		"wrong field case":     []byte(`{"version":1,"PublicKey":"` + origEnv.PublicKey + `","signature":"` + origEnv.Signature + `"}`),
		"unknown json field":   []byte(`{"version":1,"extra":true,"publicKey":"` + origEnv.PublicKey + `","signature":"` + origEnv.Signature + `"}`),
		"trailing json":        append(append([]byte(nil), origSig...), []byte(`{"extra":1}`)...),
		"null algorithm":       []byte(`{"version":1,"algorithm":null,"publicKey":"` + origEnv.PublicKey + `","signature":"` + origEnv.Signature + `"}`),
		"wrong version 2":      []byte(`{"version":2,"publicKey":"` + origEnv.PublicKey + `","signature":"` + origEnv.Signature + `"}`),
		"float version":        []byte(`{"version":1.5,"publicKey":"` + origEnv.PublicKey + `","signature":"` + origEnv.Signature + `"}`),
		"wrong algorithm":      []byte(`{"version":1,"algorithm":"rsa","publicKey":"` + origEnv.PublicKey + `","signature":"` + origEnv.Signature + `"}`),
		"unpadded base64":      []byte(`{"version":1,"publicKey":"` + strings.TrimRight(origEnv.PublicKey, "=") + `","signature":"` + origEnv.Signature + `"}`),
		"url-safe base64":      []byte(`{"version":1,"publicKey":"` + base64.URLEncoding.EncodeToString(urlSafePub) + `","signature":"` + origEnv.Signature + `"}`),
		"newline in base64":    []byte(`{"version":1,"publicKey":"` + origEnv.PublicKey[:8] + `\n` + origEnv.PublicKey[8:] + `","signature":"` + origEnv.Signature + `"}`),
		"wrong key length":     []byte(`{"version":1,"publicKey":"` + base64.StdEncoding.EncodeToString(pub[:16]) + `","signature":"` + origEnv.Signature + `"}`),
		"wrong sig length":     []byte(`{"version":1,"publicKey":"` + origEnv.PublicKey + `","signature":"` + base64.StdEncoding.EncodeToString([]byte("short")) + `"}`),
		"flipped signature":    []byte(`{"version":1,"publicKey":"` + origEnv.PublicKey + `","signature":"` + string(tamperedSig) + `"}`),
		"different key sig":    []byte(`{"version":1,"publicKey":"` + origEnv.PublicKey + `","signature":"` + base64.StdEncoding.EncodeToString(wrongKeySig) + `"}`),
		"wrong domain message": []byte(`{"version":1,"publicKey":"` + origEnv.PublicKey + `","signature":"` + base64.StdEncoding.EncodeToString(wrongDomain) + `"}`),
		"oversized envelope":   bytes.Repeat([]byte(" "), maxSignature+10),
	}

	for name, bad := range badEnvelopes {
		t.Run("dir_"+name, func(t *testing.T) {
			d := t.TempDir()
			copyPluginDir(t, baseDir, d)
			if err := os.WriteFile(filepath.Join(d, SignatureName), bad, 0644); err != nil {
				t.Fatal(err)
			}
			if _, err := Read(Directory(d)); err == nil {
				t.Fatalf("directory with %s was accepted", name)
			}
		})
		t.Run("zip_"+name, func(t *testing.T) {
			files := make(map[string][]byte, len(signed.files))
			for k, v := range signed.files {
				files[k] = v
			}
			files[SignatureName] = bad
			z := filepath.Join(t.TempDir(), "bad.zip")
			buildZipFromFiles(t, z, files)
			if _, err := Read(Archive(z)); err == nil {
				t.Fatalf("zip with %s was accepted", name)
			}
		})
	}

	// 3. 缓存被篡改时，Store.Select / Store.Resolve / Store.Installed 必须拒绝
	store := Store(t.TempDir())
	installed, err := store.Install(Directory(baseDir))
	if err != nil {
		t.Fatal(err)
	}
	cachedSigPath := filepath.Join(store.cacheDirectory(installed.Digest), SignatureName)
	if err := os.WriteFile(cachedSigPath, []byte(`{"version":1,"publicKey":"`+origEnv.PublicKey+`","signature":"`+string(tamperedSig)+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Installed(); err == nil {
		t.Fatal("tampered cached signature.json was not rejected by Installed()")
	}
	if _, err := store.Select(installed.Manifest.ID, installed.Manifest.Version, installed.Digest); err == nil {
		t.Fatal("tampered cached signature.json was not rejected by Select()")
	}
}

func TestPrivateKeyPEMRoundTripAndRejection(t *testing.T) {
	pub, priv, err := GenerateSigningKeypair()
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(t.TempDir(), "publisher.key")
	if err := WritePrivateKeyFile(keyPath, priv); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("expected 0600 key permissions, got %o", info.Mode().Perm())
	}
	if err := WritePrivateKeyFile(keyPath, priv); err == nil {
		t.Fatal("expected WritePrivateKeyFile to refuse overwriting existing key")
	}
	parsed, err := ReadPrivateKeyFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(parsed, priv) || PublisherFingerprint(parsed.Public().(ed25519.PublicKey)) != PublisherFingerprint(pub) {
		t.Fatal("parsed private key did not match generated keypair")
	}

	_, err = ParsePrivateKeyPEM([]byte("not-a-pem"))
	if err == nil {
		t.Fatal("expected invalid PEM error")
	}
	// 确认即使包含非 PEM 尾部数据也会被拒绝
	pemBytes, _ := EncodePrivateKeyPEM(priv)
	if _, err := ParsePrivateKeyPEM(append(pemBytes, []byte("trailing")...)); err == nil {
		t.Fatal("expected trailing PEM data to fail")
	}
	// 非 Ed25519 的 PKCS#8 私钥必须被拒绝，且错误信息不回显密钥内容
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, err := x509.MarshalPKCS8PrivateKey(ecKey)
	if err != nil {
		t.Fatal(err)
	}
	ecPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecDER})
	if _, err := ParsePrivateKeyPEM(ecPEM); err == nil || strings.Contains(err.Error(), "BEGIN") {
		t.Fatalf("expected non-Ed25519 key rejection without leaking PEM: %v", err)
	}
}

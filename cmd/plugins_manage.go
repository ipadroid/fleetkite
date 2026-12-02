package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ipadroid/fleetkite/internal/workflow"
	"github.com/ipadroid/fleetkite/pkg/extension"
)

func (c cli) keygenPlugin(outKey, pubOut, format string) int {
	pub, priv, err := extension.GenerateSigningKeypair()
	if err != nil {
		return c.errorf(exitFailed, "generate signing key: %v", err)
	}
	if err := extension.WritePrivateKeyFile(outKey, priv); err != nil {
		return c.errorf(exitFailed, "write private key: %v", err)
	}
	if pubOut != "" {
		if err := extension.WritePublicKeyFile(pubOut, pub); err != nil {
			_ = os.Remove(outKey)
			return c.errorf(exitFailed, "write public key: %v", err)
		}
	}
	fingerprint := extension.PublisherFingerprint(pub)
	pubBase64 := base64.StdEncoding.EncodeToString(pub)
	if format == "json" {
		return c.emitJSON(struct {
			Publisher      string `json:"publisher"`
			PublicKey      string `json:"publicKey"`
			PrivateKeyPath string `json:"privateKeyPath"`
			PublicKeyPath  string `json:"publicKeyPath,omitempty"`
		}{
			Publisher:      fingerprint,
			PublicKey:      pubBase64,
			PrivateKeyPath: outKey,
			PublicKeyPath:  pubOut,
		})
	}
	fmt.Fprintf(c.out, "Generated Ed25519 signing key: %s\nPublisher: %s\nPublic key: %s\n", outKey, fingerprint, pubBase64)
	if pubOut != "" {
		fmt.Fprintf(c.out, "Public key file: %s\n", pubOut)
	}
	return 0
}

func (c cli) signPlugin(input, keyFile, outputPath, format string) int {
	info, err := os.Lstat(input)
	if err != nil {
		return c.errorf(exitUsage, "%v", err)
	}
	if info.IsDir() && keyInsideDirectory(input, keyFile) {
		return c.errorf(exitUsage, "signing key must not be inside plugin directory %q", input)
	}
	source, err := extension.OpenSource(input)
	if err != nil {
		return c.errorf(exitUsage, "%v", err)
	}
	priv, err := extension.ReadPrivateKeyFile(keyFile)
	if err != nil {
		return c.errorf(exitUsage, "read signing key: %v", err)
	}
	var bundle extension.VerifiedBundle
	switch {
	case outputPath != "":
		bundle, err = extension.WriteSignedArchive(source, outputPath, priv)
	case info.IsDir():
		bundle, err = extension.SignDirectory(input, priv)
	default:
		bundle, err = extension.SignArchive(input, priv)
	}
	if err != nil {
		return c.errorf(exitFailed, "sign plugin: %v", err)
	}
	if format == "json" {
		return c.emitJSON(workflow.ExternalPluginInfo(bundle))
	}
	fmt.Fprintf(c.out, "Signed %s@%s\nSHA-256: %s\nPublisher: %s\n", bundle.Manifest.ID, bundle.Manifest.Version, bundle.Digest, bundle.Publisher)
	return 0
}

func (c cli) verifyPlugin(input, format string) int {
	source, err := extension.OpenSource(input)
	if err != nil {
		return c.errorf(exitUsage, "%v", err)
	}
	bundle, err := extension.Read(source)
	if err != nil {
		return c.errorf(exitFailed, "verify plugin: %v", err)
	}
	if format == "json" {
		return c.emitJSON(workflow.ExternalPluginInfo(bundle))
	}
	publisher := bundle.Publisher
	if publisher == "" {
		publisher = "unsigned"
	}
	fmt.Fprintf(c.out, "Verified %s@%s\nSHA-256: %s\nPublisher: %s\n", bundle.Manifest.ID, bundle.Manifest.Version, bundle.Digest, publisher)
	return 0
}

func keyInsideDirectory(dir, keyPath string) bool {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	absKey, err := filepath.Abs(keyPath)
	if err != nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(absDir); err == nil {
		absDir = resolved
	}
	if resolved, err := filepath.EvalSymlinks(absKey); err == nil {
		absKey = resolved
	}
	rel, err := filepath.Rel(absDir, absKey)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func (c cli) managePlugin(store extension.Store, action, input, format, project, version, digest, rootsFile, scopesFile string, yes bool) int {
	if action == "install" {
		source, err := extension.OpenSource(input)
		if err != nil {
			return c.errorf(exitUsage, "%v", err)
		}
		bundle, err := store.Install(source)
		if err != nil {
			return c.errorf(exitFailed, "install plugin: %v", err)
		}
		if format == "json" {
			return c.emitJSON(workflow.ExternalPluginInfo(bundle))
		}
		if bundle.Publisher != "" {
			fmt.Fprintf(c.out, "Installed %s@%s (%s, publisher %s)\n", bundle.Manifest.ID, bundle.Manifest.Version, bundle.Digest, bundle.Publisher)
		} else {
			fmt.Fprintf(c.out, "Installed %s@%s (%s)\n", bundle.Manifest.ID, bundle.Manifest.Version, bundle.Digest)
		}
		return 0
	}
	bundle, err := store.Select(input, version, digest)
	if err != nil {
		return c.errorf(exitUsage, "%v", err)
	}
	switch action {
	case "lock":
		if project == "" {
			project = "."
		}
		err = extension.PinProject(project, bundle)
	case "trust":
		scopes, err := pluginApprovalScopes(store, bundle, rootsFile, scopesFile)
		if err != nil {
			return c.errorf(exitUsage, "read plugin approval scopes: %v", err)
		}
		publisher := bundle.Publisher
		if publisher == "" {
			publisher = "unsigned"
		}
		fmt.Fprintf(c.err, "Approve %s@%s\nSHA-256: %s\nPublisher: %s\nPermissions: %s\n", bundle.Manifest.ID, bundle.Manifest.Version, bundle.Digest, publisher, strings.Join(bundle.Manifest.Permissions, ", "))
		if len(scopes.TextRoots) > 0 {
			text, _ := json.MarshalIndent(scopes.TextRoots, "", "  ")
			if rootsFile == "" && scopesFile == "" {
				fmt.Fprintln(c.err, "Suggested remote roots from an earlier approval:")
			} else {
				fmt.Fprintln(c.err, "Remote roots:")
			}
			fmt.Fprintln(c.err, string(text))
		}
		for _, alias := range slices.Sorted(maps.Keys(scopes.HTTPEndpoints)) {
			endpoint := scopes.HTTPEndpoints[alias]
			fmt.Fprintf(c.err, "HTTP endpoint %s: %s %s (Authorization=%t, dynamic path segment=%t, query keys=%v, URL in --scopes file)\n", alias, endpoint.Method, endpoint.Location, endpoint.AllowAuthorization, endpoint.AppendPathSegment, endpoint.QueryKeys)
		}
		if len(scopes.CommandProfiles) > 0 {
			fmt.Fprintf(c.err, "Command profiles: %s\n", strings.Join(scopes.CommandProfiles, ", "))
		}
		for _, unit := range slices.Sorted(maps.Keys(scopes.ServiceUnits)) {
			fmt.Fprintf(c.err, "Service unit %s: %s\n", unit, strings.Join(scopes.ServiceUnits[unit], ", "))
		}
		for _, alias := range slices.Sorted(maps.Keys(scopes.ProbeEndpoints)) {
			endpoint := scopes.ProbeEndpoints[alias]
			fmt.Fprintf(c.err, "Network probe %s: %s %q port %d (TLS=%t)\n", alias, endpoint.Location, endpoint.Host, endpoint.Port, endpoint.TLS)
		}
		for _, port := range scopes.FirewallPorts {
			fmt.Fprintf(c.err, "Firewall port: %d/%s\n", port.Port, port.Protocol)
		}
		if len(scopes.Packages) != 0 {
			fmt.Fprintf(c.err, "Packages: %s\n", strings.Join(scopes.Packages, ", "))
		}
		for _, alias := range slices.Sorted(maps.Keys(scopes.ArtifactSources)) {
			source := scopes.ArtifactSources[alias]
			fmt.Fprintf(c.err, "Artifact %s: %s SHA-256 %s (redirect hosts=%v, URL in --scopes file)\n", alias, source.Format, source.SHA256, source.RedirectHosts)
		}
		if !yes {
			fmt.Fprint(c.err, "Approve this digest and scope? [y/N] ")
			response, _ := bufio.NewReader(c.in).ReadString('\n')
			if normalized := strings.ToLower(strings.TrimSpace(response)); normalized != "y" && normalized != "yes" {
				return c.errorf(exitFailed, "plugin approval declined")
			}
		}
		if err = store.ApproveWithScopes(bundle, scopes); err != nil {
			return c.errorf(exitFailed, "plugins trust: %v", err)
		}
	case "revoke":
		err = store.Revoke(bundle)
	}
	if err != nil {
		return c.errorf(exitFailed, "plugins %s: %v", action, err)
	}
	if format == "json" {
		return c.emitJSON(workflow.ExternalPluginInfo(bundle))
	}
	fmt.Fprintf(c.out, "plugins %s: %s@%s (%s)\n", action, bundle.Manifest.ID, bundle.Manifest.Version, bundle.Digest)
	return 0
}

func pluginApprovalScopes(store extension.Store, bundle extension.VerifiedBundle, rootsFile, scopesFile string) (extension.ApprovalScopes, error) {
	if scopesFile != "" {
		file, err := os.Open(scopesFile)
		if err != nil {
			return extension.ApprovalScopes{}, err
		}
		defer file.Close()
		return extension.DecodeScopes(file)
	}
	if rootsFile == "" {
		roots, err := store.SuggestedRoots(bundle)
		return extension.ApprovalScopes{TextRoots: roots}, err
	}
	file, err := os.Open(rootsFile)
	if err != nil {
		return extension.ApprovalScopes{}, err
	}
	defer file.Close()
	roots, err := extension.DecodeRoots(file)
	return extension.ApprovalScopes{TextRoots: roots}, err
}

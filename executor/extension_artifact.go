package executor

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

const maxExtensionArtifacts = 48 << 20
const maxExtensionArchive = 128 << 20

func (h *extensionHost) FetchArtifact(ctx context.Context, alias string) (extension.ArtifactOutcome, error) {
	source, approved := h.resources.ArtifactSources[alias]
	if !approved {
		return extension.ArtifactOutcome{}, fmt.Errorf("artifact source is not approved")
	}
	if err := h.countCapabilityCall(); err != nil {
		return extension.ArtifactOutcome{}, err
	}
	if _, present := h.artifacts[alias]; present {
		return extension.ArtifactOutcome{Alias: alias, Status: extension.OperationUnchanged}, nil
	}
	remaining := maxExtensionArtifacts
	for _, data := range h.artifacts {
		remaining -= len(data)
	}
	if remaining <= 0 {
		return extension.ArtifactOutcome{}, fmt.Errorf("artifact task byte limit exceeded")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
	if err != nil {
		return extension.ArtifactOutcome{}, fmt.Errorf("invalid approved artifact URL")
	}
	transport := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 32 << 10}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(next *http.Request, previous []*http.Request) error {
		target := next.URL
		if len(previous) > 3 || target.Scheme != "https" || target.User != nil ||
			(target.Port() != "" && target.Port() != "443") || target.Fragment != "" ||
			!slices.Contains(source.RedirectHosts, strings.ToLower(target.Hostname())) {
			return http.ErrUseLastResponse
		}
		// The origin may put signed credentials in its redirect URL. Do not
		// forward a Referer containing any previous artifact URL.
		next.Header.Del("Referer")
		return nil
	}}
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return extension.ArtifactOutcome{}, ctx.Err()
		}
		return extension.ArtifactOutcome{}, fmt.Errorf("approved artifact download failed")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return extension.ArtifactOutcome{}, fmt.Errorf("artifact download returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, int64(remaining)+1))
	if err != nil || len(data) > remaining {
		return extension.ArtifactOutcome{}, fmt.Errorf("artifact exceeds task byte limit or could not be read")
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != source.SHA256 {
		return extension.ArtifactOutcome{}, fmt.Errorf("artifact SHA-256 does not match approval")
	}
	if h.artifacts == nil {
		h.artifacts = make(map[string][]byte)
	}
	h.artifacts[alias] = data
	return extension.ArtifactOutcome{Alias: alias, Status: extension.OperationUnchanged}, nil
}

func (h *extensionHost) ExtractArtifact(ctx context.Context, req extension.ExtractRequest) (extension.OperationOutcome, error) {
	var empty extension.OperationOutcome
	body, fetched := h.artifacts[req.Alias]
	if !fetched {
		return empty, fmt.Errorf("artifact must be verified by artifact.fetch in this invocation")
	}
	if err := h.countCapabilityCall(); err != nil {
		return empty, err
	}
	store, remote, err := h.fileScope(ctx, req.Root, req.Path, maxExtensionArtifacts)
	if err != nil {
		return empty, err
	}
	limit := transferLimit(store.security)
	data, err := approvedArchiveMember(ctx, h.resources.ArtifactSources[req.Alias].Format, req.Member, body, limit)
	if err != nil {
		return empty, err
	}
	attrs := FileAttributes{Mode: "0644"}
	if req.Executable {
		attrs.Mode = "0755"
	}
	prior, err := store.Snapshot(ctx, remote, attrs)
	if err != nil {
		return empty, err
	}
	changed := !prior.Exists || !prior.MatchesAttributes || !bytes.Equal(prior.Contents, data)
	if changed && !h.check {
		writes, err := store.WriteWithOutcome(ctx, remote, prior, attrs, data)
		h.writes.Merge(writes)
		if err != nil {
			return empty, err
		}
	}
	if changed && h.diff {
		h.appendDiff(req.Path+" (sha256)", artifactDigest(prior.Contents, prior.Exists), artifactDigest(data, true), prior.Exists)
	}
	return h.recordChange("archive.extract", changed), nil
}

func artifactDigest(data []byte, exists bool) string {
	if !exists {
		return ""
	}
	return fmt.Sprintf("%x\n", sha256.Sum256(data))
}

func approvedArchiveMember(ctx context.Context, format, member string, body []byte, limit int64) ([]byte, error) {
	if format == "raw" {
		if member != "" || int64(len(body)) > limit {
			return nil, fmt.Errorf("raw artifact requires an empty member and must fit the project file limit")
		}
		return body, nil
	}
	if !validArchiveMember(member) {
		return nil, fmt.Errorf("invalid archive member path")
	}
	var selected []byte
	found := false
	entries := make(map[string]bool)
	budget := int64(maxExtensionArchive)
	take := func(name string, directory bool, size int64, reader io.Reader) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if directory {
			name = strings.TrimSuffix(name, "/")
		}
		if !validArchiveMember(name) || len(entries) >= 4096 || size < 0 || size > budget {
			return fmt.Errorf("unsafe or oversized archive member")
		}
		if _, seen := entries[name]; seen {
			return fmt.Errorf("duplicate archive member")
		}
		entries[name] = directory
		budget -= size
		if name != member || directory {
			return nil
		}
		if size > limit {
			return fmt.Errorf("selected artifact member exceeds project file limit")
		}
		data, err := io.ReadAll(io.LimitReader(reader, size+1))
		if err != nil || int64(len(data)) != size {
			return fmt.Errorf("could not verify selected archive member size")
		}
		found, selected = true, data
		return nil
	}
	switch format {
	case "zip":
		archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			return nil, fmt.Errorf("invalid ZIP artifact")
		}
		for _, file := range archive.File {
			if !file.Mode().IsRegular() && !file.Mode().IsDir() {
				return nil, fmt.Errorf("ZIP contains a link or special entry")
			}
			if file.UncompressedSize64 > maxExtensionArchive {
				return nil, fmt.Errorf("ZIP member exceeds size limit")
			}
			if file.Name != member {
				if err := take(file.Name, file.Mode().IsDir(), int64(file.UncompressedSize64), nil); err != nil {
					return nil, err
				}
				continue
			}
			reader, err := file.Open()
			if err != nil {
				return nil, fmt.Errorf("could not open ZIP member")
			}
			err = take(file.Name, file.Mode().IsDir(), int64(file.UncompressedSize64), reader)
			reader.Close()
			if err != nil {
				return nil, err
			}
		}
	case "tar.gz":
		compressed, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("invalid gzip artifact")
		}
		defer compressed.Close()
		stream := &io.LimitedReader{R: compressed, N: maxExtensionArchive + 8<<20}
		archive := tar.NewReader(stream)
		for {
			header, err := archive.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("invalid or oversized tar archive")
			}
			if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeDir {
				return nil, fmt.Errorf("tar contains a link or special entry")
			}
			if err := take(header.Name, header.Typeflag == tar.TypeDir, header.Size, archive); err != nil {
				return nil, err
			}
		}
		if stream.N == 0 {
			return nil, fmt.Errorf("tar exceeds expansion limit")
		}
	default:
		return nil, fmt.Errorf("unsupported artifact format")
	}
	if !found {
		return nil, fmt.Errorf("approved archive member not found")
	}
	// A file cannot also be an ancestor of another archive member.
	for name := range entries {
		for index := strings.LastIndexByte(name, '/'); index >= 0; index = strings.LastIndexByte(name, '/') {
			name = name[:index]
			if isDir, exists := entries[name]; exists && !isDir {
				return nil, fmt.Errorf("archive member conflicts with its parent")
			}
		}
	}
	return selected, nil
}

func validArchiveMember(name string) bool {
	return name != "." && len(name) <= 1024 && fs.ValidPath(name) && !strings.ContainsAny(name, ":\\\x00\r\n")
}

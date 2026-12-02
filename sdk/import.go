package sdk

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"gopkg.in/yaml.v3"
)

const (
	maxImportYAML   = 4 << 20
	maxImportBundle = 512 << 20
	maxImportFiles  = 4000
)

// ImportProject creates a project from a standalone YAML file or a ZIP with assets.
func (a *FleetKite) ImportProject(filename string) (*Project, error) {
	ext := filepath.Ext(filename)
	name := strings.TrimSpace(strings.TrimSuffix(filepath.Base(filename), ext))
	if name == "" {
		name = "Imported playbook"
	}
	var data []byte
	var directory string
	var err error
	switch strings.ToLower(ext) {
	case ".yml", ".yaml":
		file, err := os.Open(filename)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		data, err = readImportYAML(file)
		if err != nil {
			return nil, err
		}
		if err := validateImportPlaybook(data); err != nil {
			return nil, err
		}
	case ".zip":
		data, directory, err = a.readProjectBundle(filename)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("choose a .yml, .yaml or .zip file")
	}

	saved := false
	if directory != "" {
		defer func() {
			if !saved {
				_ = os.RemoveAll(directory)
			}
		}()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	ref := ""
	var missing []string
	if directory != "" {
		ref = filepath.Base(directory)
		catalogue, err := a.pluginsInDirectory(directory)
		if err != nil {
			return nil, err
		}
		missing = catalogue.Missing
	}
	id, name, err := a.store.CreateImportedProject(name, string(data), ref)
	if err != nil {
		return nil, err
	}
	saved = true
	return &Project{ID: id, Name: name, Config: string(data), BundleDirectory: directory, MissingPlugins: missing}, nil
}

func readImportYAML(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxImportYAML+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxImportYAML {
		return nil, fmt.Errorf("playbook exceeds the 4 MiB import limit")
	}
	return data, nil
}

// Check the editor's playbook shape without resolving roles, inventory scripts or hosts.
func validateImportPlaybook(data []byte) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document interface{}
	if err := decoder.Decode(&document); err != nil {
		return fmt.Errorf("read playbook YAML: %w", err)
	}
	var extra interface{}
	if err := decoder.Decode(&extra); err == nil {
		return fmt.Errorf("expected one YAML document")
	} else if !errors.Is(err, io.EOF) {
		return fmt.Errorf("read playbook YAML: %w", err)
	}

	var plays []interface{}
	switch value := document.(type) {
	case []interface{}:
		plays = value
	case map[string]interface{}:
		if raw, exists := value["plays"]; exists {
			plays, _ = raw.([]interface{})
		} else {
			tasks, _ := value["tasks"].([]interface{})
			roles, _ := value["roles"].([]interface{})
			if len(tasks)+len(roles) > 0 {
				plays = []interface{}{value}
			}
		}
	}
	if len(plays) == 0 {
		return fmt.Errorf("the file must contain a playbook with at least one play or task")
	}
	for _, raw := range plays {
		play, ok := raw.(map[string]interface{})
		if !ok {
			return fmt.Errorf("each play must be a YAML mapping")
		}
		for _, field := range []string{"tasks", "handlers"} {
			if value, exists := play[field]; exists {
				tasks, ok := value.([]interface{})
				if !ok {
					return fmt.Errorf("%s must be a list of tasks", field)
				}
				for _, task := range tasks {
					if _, ok := task.(map[string]interface{}); !ok {
						return fmt.Errorf("each item in %s must be a task mapping", field)
					}
				}
			}
		}
	}
	return nil
}

type projectBundleFile struct {
	name string
	file *zip.File
}

func (a *FleetKite) readProjectBundle(filename string) ([]byte, string, error) {
	archive, err := zip.OpenReader(filename)
	if err != nil {
		return nil, "", fmt.Errorf("open project ZIP: %w", err)
	}
	defer archive.Close()
	files, err := listProjectBundle(archive.File)
	if err != nil {
		return nil, "", err
	}
	var entry *zip.File
	for _, item := range files {
		if item.file.FileInfo().IsDir() {
			continue
		}
		if item.name == extension.LockName {
			file, err := item.file.Open()
			if err != nil {
				return nil, "", err
			}
			_, lockErr := extension.DecodeLock(file)
			file.Close()
			if lockErr != nil {
				return nil, "", lockErr
			}
		}
		if isBundleEntryName(item.name) {
			if entry != nil {
				return nil, "", fmt.Errorf("ZIP contains more than one entry playbook")
			}
			entry = item.file
		}
	}
	if entry == nil {
		return nil, "", fmt.Errorf("ZIP must contain playbook.yml or config.yml in its root directory")
	}
	if entry.UncompressedSize64 > maxImportYAML {
		return nil, "", fmt.Errorf("playbook exceeds the 4 MiB import limit")
	}
	input, err := entry.Open()
	if err != nil {
		return nil, "", err
	}
	data, readErr := readImportYAML(input)
	input.Close()
	if readErr != nil {
		return nil, "", readErr
	}
	if err := validateImportPlaybook(data); err != nil {
		return nil, "", err
	}

	bundles := a.store.ProjectBundlesDir()
	if err := os.MkdirAll(bundles, 0700); err != nil {
		return nil, "", err
	}
	if info, err := os.Lstat(bundles); err != nil || !info.IsDir() {
		return nil, "", fmt.Errorf("project bundle storage is not a directory: %s", bundles)
	}
	directory, err := os.MkdirTemp(bundles, "bundle-")
	if err != nil {
		return nil, "", err
	}
	if err := extractProjectAssets(files, entry, directory); err != nil {
		_ = os.RemoveAll(directory)
		return nil, "", err
	}
	return data, directory, nil
}

func listProjectBundle(entries []*zip.File) ([]projectBundleFile, error) {
	if len(entries) > maxImportFiles {
		return nil, fmt.Errorf("ZIP contains more than %d entries", maxImportFiles)
	}
	var total uint64
	seen := make(map[string]bool)
	files := make([]projectBundleFile, 0, len(entries))
	for _, file := range entries {
		name := strings.TrimSuffix(file.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:") || !filepath.IsLocal(filepath.FromSlash(name)) {
			return nil, fmt.Errorf("invalid ZIP path %q", file.Name)
		}
		mode := file.Mode()
		if !mode.IsRegular() && !mode.IsDir() {
			return nil, fmt.Errorf("unsupported ZIP entry %q", file.Name)
		}
		if path.Base(name) == ".DS_Store" || strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		if file.UncompressedSize64 > maxImportBundle-total {
			return nil, fmt.Errorf("ZIP exceeds the 512 MiB expanded size limit")
		}
		total += file.UncompressedSize64
		key := strings.ToLower(name)
		if seen[key] {
			return nil, fmt.Errorf("duplicate ZIP entry %q", file.Name)
		}
		seen[key] = true
		files = append(files, projectBundleFile{name: name, file: file})
	}
	for _, item := range files {
		if item.file.FileInfo().IsDir() || !isBundleEntryName(path.Base(item.name)) || path.Dir(item.name) == "." {
			continue
		}
		prefix := path.Dir(item.name)
		if strings.Contains(prefix, "/") {
			continue
		}
		wrapped := true
		for _, other := range files {
			if other.name == prefix && other.file.FileInfo().IsDir() {
				continue
			}
			if !strings.HasPrefix(other.name, prefix+"/") {
				wrapped = false
				break
			}
		}
		if wrapped {
			unwrapped := files[:0]
			for _, entry := range files {
				if entry.name != prefix {
					entry.name = strings.TrimPrefix(entry.name, prefix+"/")
					unwrapped = append(unwrapped, entry)
				}
			}
			return unwrapped, nil
		}
	}
	return files, nil
}

func isBundleEntryName(name string) bool {
	switch strings.ToLower(name) {
	case "playbook.yml", "playbook.yaml", "config.yml", "config.yaml":
		return true
	}
	return false
}

func extractProjectAssets(files []projectBundleFile, entry *zip.File, directory string) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, item := range files {
		// The entry playbook belongs in the encrypted project database.
		if item.file == entry {
			continue
		}
		name := filepath.FromSlash(item.name)
		if item.file.FileInfo().IsDir() {
			if err := root.MkdirAll(name, 0700); err != nil {
				return err
			}
			continue
		}
		if err := root.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		if err := extractProjectAsset(root, name, item.file); err != nil {
			return fmt.Errorf("extract %s: %w", item.name, err)
		}
	}
	return nil
}

func extractProjectAsset(root *os.Root, name string, file *zip.File) error {
	input, err := file.Open()
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	expected := int64(file.UncompressedSize64)
	n, copyErr := io.Copy(output, io.LimitReader(input, expected+1))
	closeErr := output.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		return err
	}
	if n != expected {
		return fmt.Errorf("ZIP entry size mismatch")
	}
	return nil
}

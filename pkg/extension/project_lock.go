package extension

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
)

const LockName = "plugins.lock.json"

type Pin struct {
	Version string `json:"version"`
	Digest  string `json:"sha256"`
}

type ProjectLock struct {
	Version int            `json:"version"`
	Plugins map[string]Pin `json:"plugins"`
}

func ReadLock(dir string) (ProjectLock, error) {
	filename := filepath.Join(dir, LockName)
	info, err := os.Lstat(filename)
	if errors.Is(err, os.ErrNotExist) {
		return ProjectLock{Version: 1, Plugins: map[string]Pin{}}, nil
	}
	if err != nil {
		return ProjectLock{}, err
	}
	if !info.Mode().IsRegular() {
		return ProjectLock{}, fmt.Errorf("%s must be a regular file", LockName)
	}
	file, err := os.Open(filename)
	if err != nil {
		return ProjectLock{}, err
	}
	defer file.Close()
	return DecodeLock(file)
}

func DecodeLock(r io.Reader) (ProjectLock, error) {
	var result ProjectLock
	if err := readJSON(r, &result); err != nil {
		return result, fmt.Errorf("%s: %w", LockName, err)
	}
	if result.Version != 1 || result.Plugins == nil {
		return result, fmt.Errorf("%s: require version 1 and a plugins object", LockName)
	}
	return result, validateProjectPins(result.Plugins)
}

func validateProjectPins(pins map[string]Pin) error {
	for id, pin := range pins {
		if !ValidID(id) || !validVersion(pin.Version) || !digestPattern.MatchString(pin.Digest) {
			return fmt.Errorf("%s: invalid pin for %q", LockName, id)
		}
	}
	return nil
}

func PinProject(dir string, bundle VerifiedBundle) error {
	return updateProjectLock(dir, func(pins map[string]Pin) error {
		pins[bundle.Manifest.ID] = Pin{Version: bundle.Manifest.Version, Digest: bundle.Digest}
		return nil
	})
}

// SetProjectPin changes one dependency after comparing the version shown to the user.
func SetProjectPin(dir, id, previous string, next *Pin) error {
	return updateProjectLock(dir, func(pins map[string]Pin) error {
		if pins[id].Digest != previous {
			return fmt.Errorf("project plugin selection changed; refresh the project")
		}
		if next == nil {
			delete(pins, id)
			return nil
		}
		pins[id] = *next
		return nil
	})
}

// SaveWithProjectPins adds first-use dependencies while holding the project lock.
func SaveWithProjectPins(dir string, pins map[string]Pin, save func() error) error {
	return saveProjectPins(dir, nil, pins, save)
}

// SaveWithExactProjectPins is for self-contained documents whose complete
// dependency set is known. It removes unused pins only if the lock still
// matches the reviewed snapshot. Changing an existing version is forbidden.
func SaveWithExactProjectPins(dir string, previous ProjectLock, pins map[string]Pin, save func() error) error {
	if previous.Version != 1 || previous.Plugins == nil {
		return errors.New("missing project lock snapshot")
	}
	return saveProjectPins(dir, &previous, pins, save)
}

func saveProjectPins(dir string, previous *ProjectLock, pins map[string]Pin, save func() error) error {
	if err := validateProjectPins(pins); err != nil {
		return err
	}
	filename := filepath.Join(dir, LockName)
	return withFileLock(filename, func() error {
		lock, err := ReadLock(dir)
		if err != nil {
			return err
		}
		if previous != nil && !maps.Equal(previous.Plugins, lock.Plugins) {
			return errors.New("project plugin selection changed; refresh the project")
		}
		next := ProjectLock{Version: 1, Plugins: make(map[string]Pin)}
		if previous == nil {
			maps.Copy(next.Plugins, lock.Plugins)
		}
		for id, pin := range pins {
			if current, exists := lock.Plugins[id]; exists && current != pin {
				return fmt.Errorf("project plugin %s uses version %s (%s); reload the project before saving", id, current.Version, current.Digest)
			}
			next.Plugins[id] = pin
		}
		if maps.Equal(next.Plugins, lock.Plugins) {
			return save()
		}
		_, statErr := os.Lstat(filename)
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return statErr
		}
		if err := atomicJSON(filename, next); err != nil {
			return err
		}
		if err := save(); err != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return errors.Join(err, os.Remove(filename))
			}
			return errors.Join(err, atomicJSON(filename, lock))
		}
		return nil
	})
}

func updateProjectLock(dir string, update func(map[string]Pin) error) error {
	filename := filepath.Join(dir, LockName)
	return withFileLock(filename, func() error {
		current, err := ReadLock(dir)
		if err != nil {
			return err
		}
		if err := update(current.Plugins); err != nil {
			return err
		}
		if err := validateProjectPins(current.Plugins); err != nil {
			return err
		}
		return atomicJSON(filename, current)
	})
}

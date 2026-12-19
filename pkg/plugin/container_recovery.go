package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/ipadroid/fleetkite/pkg/util"
)

// The controller journals identities only, never environment values or
// credentials. The lock spans recovery, inspection and the new operation.
type replacementRecord struct {
	Original  string
	Candidate string
	Token     string
	Running   *bool
	Commit    bool
}

var replacementToken = regexp.MustCompile("^[A-Z2-7]{26,64}$")

func (r *containerReplacement) lock(ctx context.Context) (func(), error) {
	root := os.Getenv("FLEETKITE_DATA_DIR")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		root = filepath.Join(home, ".fleetkite")
	}
	dir := filepath.Join(root, "container-recovery")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	user := ""
	if client := r.conn.GetClient(); client != nil {
		user = client.User()
	}
	address := r.conn.Address()
	if address == "" {
		return nil, errors.New("missing SSH target for container recovery")
	}
	key := sha256.Sum256([]byte(strings.Join([]string{address, user, r.binary, r.name}, "\x00")))
	r.journal = filepath.Join(dir, fmt.Sprintf("%x.json", key))
	l := flock.New(r.journal+".lck", flock.SetPermissions(0600))
	ok, err := l.TryLockContext(ctx, 100*time.Millisecond)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("container replacement busy")
	}
	return func() { _ = l.Unlock() }, nil
}

func (r *containerReplacement) record(commit bool) error {
	data, err := json.Marshal(replacementRecord{r.original, r.candidate, r.token, &r.running, commit})
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(r.journal), ".replacement-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), r.journal)
}

type knownContainer struct {
	id, name string
	running  bool
}

func (r *containerReplacement) inspectIdentity(ref string) (knownContainer, error) {
	cmd := r.binary + " container inspect --format '{{.Id}}:{{.Name}}:{{.HostConfig.AutoRemove}}:{{.State.Status}}' -- " + util.ShellEscape(ref)
	out, stderr, err := runContainerCommand(r.ctx, r.conn, cmd)
	if err != nil {
		if strings.TrimSpace(out) == "" && containerInspectMissing(r.binary, ref, stderr, err) {
			return knownContainer{}, nil
		}
		return knownContainer{}, err
	}
	fields := strings.Split(strings.TrimSpace(out), ":")
	if len(fields) != 4 || !fullContainerID.MatchString(fields[0]) || fields[2] != "false" {
		return knownContainer{}, errors.New("ambiguous recovery identity or auto-remove container")
	}
	c := knownContainer{id: fields[0], name: strings.TrimPrefix(fields[1], "/")}
	if (ref == r.original || ref == r.candidate) && ref != c.id || ref != c.id && ref != c.name {
		return knownContainer{}, errors.New("recovery identity mismatch")
	}
	switch fields[3] {
	case "running":
		c.running = true
	case "exited", "created", "stopped":
	default:
		return knownContainer{}, errors.New("unsafe container state during recovery")
	}
	return c, nil
}

func (r *containerReplacement) recover() (bool, error) {
	f, err := os.Open(r.journal)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	raw, err := io.ReadAll(io.LimitReader(f, 1025))
	f.Close()
	if err != nil {
		return false, err
	}
	var saved replacementRecord
	if len(raw) > 1024 || json.Unmarshal(raw, &saved) != nil || saved.Running == nil || !replacementToken.MatchString(saved.Token) ||
		!fullContainerID.MatchString(saved.Original) || saved.Candidate == saved.Original ||
		(saved.Candidate != "" && !fullContainerID.MatchString(saved.Candidate)) || saved.Commit && saved.Candidate == "" {
		return false, errors.New("invalid container replacement journal")
	}
	r.original, r.candidate, r.token, r.running = saved.Original, saved.Candidate, saved.Token, *saved.Running
	if err := r.reconcile(saved.Commit); err != nil {
		return false, err
	}
	if err := os.Remove(r.journal); err != nil {
		return false, err
	}
	r.candidate = ""
	return true, nil
}

func (r *containerReplacement) reconcile(commit bool) error {
	old, err := r.inspectIdentity(r.original)
	if err != nil {
		return err
	}
	temp, backup := "fk-new-"+r.token, "fk-old-"+r.token
	ref := r.candidate
	if ref == "" {
		ref = temp
	}
	next, err := r.inspectIdentity(ref)
	if err != nil {
		return err
	}
	target, err := r.inspectIdentity(r.name)
	if err != nil {
		return err
	}
	// A changed binding, an unrelated owner or an unknown state must never
	// cause removal by name or a new deployment over an unresolved backup.
	if (old.id != "" && old.name != r.name && old.name != backup) ||
		(next.id != "" && (next.id == old.id || next.name != temp && next.name != r.name)) ||
		(target.id != "" && target.id != old.id && target.id != next.id) ||
		(old.name == r.name) != (target.id != "" && target.id == old.id) ||
		(next.name == r.name) != (target.id != "" && target.id == next.id) {
		return errors.New("container ownership changed during recovery")
	}
	if commit {
		// Once a healthy candidate was committed, only retry backup removal.
		// A failed probe must not destroy a potentially serving new instance.
		if old.running || next.name != r.name || !next.running {
			return errors.New("unexpected state after replacement commit")
		}
		if err := r.waitHealthy(r.ctx, next.id); err != nil {
			return err
		}
		if old.id != "" {
			return r.command("rm", old.id)
		}
		return nil
	}
	if r.candidate == "" && old.name != r.name {
		return errors.New("original changed before replacement was staged")
	}
	if old.id == "" {
		return errors.New("missing original container; refusing destructive recovery")
	}
	if next.id != "" {
		if (next.name == temp && next.running) || (r.candidate == "" && (next.name != temp || old.name != r.name)) {
			return errors.New("unexpected staged container state")
		}
		r.candidate = next.id
		if err := r.discard(); err != nil {
			return err
		}
	}
	if old.name != r.name {
		if err := r.command("rename", old.id, r.name); err != nil {
			return err
		}
	}
	if r.candidate != "" && r.running && !old.running {
		if err := r.command("start", old.id); err != nil {
			return err
		}
		return r.verifyRunning(old.id)
	}
	return nil
}

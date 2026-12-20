package sdk

import (
	"errors"
	"fmt"
	"slices"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/internal/auditruntime"
	"github.com/ipadroid/fleetkite/pkg/extension"
)

// prepareAuditPlan validates a read-only audit plan and resolves the exact
// pins for its external plugins without executing plugins, touching the
// network or writing files. Disabled external checks still require a pin.
// Existing pins are never switched implicitly by a choice.
func prepareAuditPlan(source string, packages extension.Store, current extension.ProjectLock, choices map[string]string) (*auditruntime.Prepared, map[string]extension.Pin, error) {
	plan, err := auditplan.Parse(source)
	if err != nil {
		return nil, nil, err
	}

	referenced := make(map[string]struct{})
	for _, task := range plan.Tasks {
		if task.Type != "audit_check" {
			referenced[task.Type] = struct{}{}
		}
	}

	choiceIDs := make([]string, 0, len(choices))
	for id := range choices {
		choiceIDs = append(choiceIDs, id)
	}
	slices.Sort(choiceIDs)
	for _, id := range choiceIDs {
		digest := choices[id]
		if _, ok := referenced[id]; !ok {
			return nil, nil, errors.New("audit plan has a plugin choice that is not referenced")
		}
		if !exactAuditPlanDigest(digest) {
			return nil, nil, fmt.Errorf("plugin %s requires an exact SHA-256", id)
		}
	}

	pluginIDs := make([]string, 0, len(referenced))
	for id := range referenced {
		pluginIDs = append(pluginIDs, id)
	}
	slices.Sort(pluginIDs)
	pins := make(map[string]extension.Pin, len(referenced))
	for _, id := range pluginIDs {
		existing, pinned := current.Plugins[id]
		if digest, chosen := choices[id]; chosen {
			bundle, err := packages.Select(id, "", digest)
			if err != nil || bundle.Manifest.ID != id || bundle.Digest != digest {
				return nil, nil, fmt.Errorf("plugin %s is unavailable at the selected exact SHA-256", id)
			}
			selected := extension.Pin{Version: bundle.Manifest.Version, Digest: bundle.Digest}
			if pinned && existing != selected {
				return nil, nil, fmt.Errorf("plugin %s pin conflicts with the existing lock", id)
			}
			pins[id] = selected
			continue
		}
		if !pinned || existing.Version == "" || !exactAuditPlanDigest(existing.Digest) {
			return nil, nil, fmt.Errorf("plugin %s requires an existing pin or an exact SHA-256", id)
		}
		bundle, err := packages.Select(id, existing.Version, existing.Digest)
		if err != nil || bundle.Manifest.ID != id || bundle.Manifest.Version != existing.Version || bundle.Digest != existing.Digest {
			return nil, nil, fmt.Errorf("plugin %s existing pin is unavailable", id)
		}
		pins[id] = existing
	}

	lock := extension.ProjectLock{Version: 1, Plugins: pins}
	prepared, err := auditruntime.Prepare(source, packages, lock)
	if err != nil {
		return nil, nil, err
	}
	return prepared, pins, nil
}

func exactAuditPlanDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

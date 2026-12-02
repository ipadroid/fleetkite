package config

import (
	"slices"
	"strings"
)

// TaskTags selects tasks after inheriting the tags on their enclosing directives.
type TaskTags struct {
	Include []string
	Skip    []string
}

func ParseTags(csv string) []string {
	var tags []string
	for _, raw := range strings.Split(csv, ",") {
		if tag := strings.TrimSpace(raw); tag != "" {
			tags = append(tags, tag)
		}
	}
	return tags
}

// InheritTags returns a copy of the child with its effective tags.
func InheritTags(child Task, parent []string) Task {
	if len(parent) != 0 {
		child.Tags = append(slices.Clone(parent), child.Tags...)
	}
	return child
}

func matchesTag(filter, tags []string) bool {
	for _, tag := range filter {
		if (tag == "untagged" && len(tags) == 0) || slices.Contains(tags, tag) {
			return true
		}
	}
	return false
}

func (f TaskTags) Skipped(task Task) bool {
	return matchesTag(f.Skip, task.Tags)
}

func (f TaskTags) Selected(task Task) bool {
	if slices.Contains(task.Tags, "never") {
		return matchesTag(f.Include, task.Tags)
	}
	return len(f.Include) == 0 || slices.Contains(task.Tags, "always") || matchesTag(f.Include, task.Tags)
}

// Visit includes a container when a child may be selected. Included files are
// resolved at runtime. Explicitly skipped inherited tags exclude the subtree.
func (f TaskTags) Visit(task Task) bool {
	if f.Skipped(task) && len(task.Tags) != 0 {
		return false
	}
	if f.Selected(task) && !f.Skipped(task) {
		return true
	}
	if task.Type == "include_tasks" || task.Type == "include_role" {
		return !slices.Contains(task.Tags, "never") || len(f.Include) > 0
	}
	for _, children := range [][]Task{task.Block, task.Rescue, task.Always} {
		for _, child := range children {
			if f.Visit(InheritTags(child, task.Tags)) {
				return true
			}
		}
	}
	return false
}

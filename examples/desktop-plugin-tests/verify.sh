#!/bin/sh
set -eu

workspace=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)

if [ "$#" -gt 1 ]; then
    printf 'Usage: %s [fleetkite-executable]\n' "$0" >&2
    exit 2
fi
cli=${1:-fleetkite}
if ! command -v "$cli" >/dev/null 2>&1; then
    printf 'FleetKite CLI not found. Pass its executable path to verify.sh.\n' >&2
    exit 2
fi

# Use a documentation-only address. The syntax check never opens SSH.
merged=$(mktemp "$workspace/.verify.XXXXXXXX")
trap 'rm -f -- "$merged"' EXIT
cat "$workspace/playbook.yml" > "$merged"
cat >> "$merged" <<'YAML'

servers:
  - ip: 192.0.2.10
    user: fixture
    groups: [fk_plugin_test]
YAML
"$cli" validate --config "$merged"

set -- "$workspace/playbook.yml" "$workspace"/tasks/*.yml "$workspace"/roles/reuse_smoke/tasks/*.yml "$workspace"/fixtures/included.yml
types=$(awk '/^[[:space:]]*type:[[:space:]]+[a-z_]+[[:space:]]*$/ { print $NF }' "$@" | LC_ALL=C sort -u)
for expected in apt assert cron debug docker expect fail file get_url git include_tasks include_vars lineinfile podman service set_fact setup shell stat systemd template transfer_file unarchive user wait_for yum
do
    if ! printf '%s\n' "$types" | awk -v expected="$expected" '$0 == expected { found = 1 } END { exit !found }'; then
        printf 'Missing task type: %s\n' "$expected" >&2
        exit 1
    fi
done
shift
{
    printf '%s\n' 'servers: [{ip: 192.0.2.10}]' 'plays:'
    for task_file do
        printf '%s\n' '- name: Validate a bundled task list' '  hosts: all' '  tasks:'
        sed 's/^/    /' "$task_file"
        printf '\n'
    done
} > "$merged"
"$cli" validate --config "$merged"
printf '%s\n' 'Verified: entry and bundled task list syntax, with 24 built-in plugins plus both include types.'

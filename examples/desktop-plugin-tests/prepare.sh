#!/bin/sh
set -eu

here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
source_suite="$here/../cli-tests"

if [ "$#" -gt 1 ]; then
    printf 'Usage: %s [new-workspace-directory]\n' "$0" >&2
    exit 2
fi
if [ "$#" -eq 1 ]; then
    mkdir -m 700 -- "$1"
    workspace=$(CDPATH= cd -- "$1" && pwd)
else
    workspace=$(mktemp -d "${TMPDIR:-/tmp}/fleetkite-desktop-plugins.XXXXXXXX")
fi

cp -R "$source_suite/tasks" "$source_suite/fixtures" "$source_suite/roles" "$workspace/"
cp "$here/README.md" "$here/verify.sh" "$workspace/"
awk '
    /^# 运行方式见/ { print "# Desktop plugin test. See README.md."; next }
    /^# 一个 play 内共享/ { next }
    /^- name: 可复用 CLI 功能回归$/ { print "- name: FleetKite 桌面插件回归"; next }
    /^  hosts: all$/ { print "  hosts: fk_plugin_test"; next }
    /^  handlers:$/ {
        print "  - name: 输出验收标记"
        print "    type: debug"
        print "    args:"
        print "      msg: FLEETKITE_PLUGIN_SUITE_PASSED"
    }
    { print }
' "$source_suite/full.yml" > "$workspace/playbook.yml"

printf '%s\n' "$workspace/playbook.yml"

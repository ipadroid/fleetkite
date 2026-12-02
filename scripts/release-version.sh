#!/usr/bin/env bash
# Print the base version, or validate a release tag and print its version.
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
version=$(cat "$root/VERSION")
if [[ ! "$version" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
    echo "VERSION must contain a numeric version such as 0.1.0." >&2
    exit 1
fi

if [[ $# -gt 0 && "$1" != "v$version" ]]; then
    echo "Release tag $1 does not match VERSION; expected v$version." >&2
    exit 1
fi

printf '%s\n' "$version"

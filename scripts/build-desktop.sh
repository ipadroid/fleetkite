#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
if [[ -n "${FLEETKITE_RELEASE_TAG:-}" ]]; then
    version=$(bash "$root/scripts/release-version.sh" "$FLEETKITE_RELEASE_TAG")
    export FLEETKITE_DISPLAY_VERSION="$version"
else
    version=$(bash "$root/scripts/release-version.sh")
    export FLEETKITE_DISPLAY_VERSION="$version-dev"
fi

cd "$root/wails-app"
# Wails v2 reads native package metadata from wails.json in its working directory.
build_state=.wails-version-build
if ! mkdir "$build_state"; then
    echo "Another versioned desktop build is using wails.json, or $build_state remains from an interrupted build." >&2
    exit 1
fi

restore_config() {
    if [[ -f "$build_state/wails.json" ]]; then
        mv -f "$build_state/wails.json" wails.json || return
    fi
    rm -f "$build_state/wails.generated.json" "$build_state/wails.backup.tmp"
    rmdir "$build_state"
}
trap restore_config EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

node - "$version" "$build_state/wails.generated.json" <<'JS'
const fs = require('node:fs');
const [version, output] = process.argv.slice(2);
const config = JSON.parse(fs.readFileSync('wails.json', 'utf8'));
config.info ??= {};
config.info.productVersion = version;
fs.writeFileSync(output, JSON.stringify(config, null, 2) + '\n');
JS
cp -p wails.json "$build_state/wails.backup.tmp"
mv "$build_state/wails.backup.tmp" "$build_state/wails.json"
mv -f "$build_state/wails.generated.json" wails.json
wails build "$@"

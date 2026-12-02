#!/bin/bash
# Build only executable outputs; examples and fixtures stay in source control.
set -euo pipefail

if [[ $# -gt 3 ]]; then
    echo "Usage: $0 [macos|linux|windows] [GOARCH] [OUTPUT]" >&2
    exit 1
fi
if [[ ${1:-} == -h || ${1:-} == --help ]]; then
    echo "Usage: $0 [macos|linux|windows] [GOARCH] [OUTPUT]"
    echo "Defaults: macos and the current Go architecture. Output: bin/."
    exit 0
fi

target_os=${1:-darwin}
case "${target_os}" in
    mac|macos|darwin)
        target_goos="darwin"
        binary_name="fleetkite-mac"
        ;;
    linux)
        target_goos="linux"
        binary_name="fleetkite-linux"
        ;;
    win|windows)
        target_goos="windows"
        binary_name="fleetkite.exe"
        ;;
    *)
        echo "Unsupported OS: ${target_os}" >&2
        echo "Supported platforms: macos (darwin), linux, windows" >&2
        exit 1
        ;;
esac

project_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
cd "${project_root}"
target_arch=${2:-$(go env GOARCH)}
output=${3:-"$project_root/bin/$binary_name"}
if [[ -n "${FLEETKITE_RELEASE_TAG:-}" ]]; then
    bash scripts/release-version.sh "$FLEETKITE_RELEASE_TAG" >/dev/null
    set -- -trimpath -ldflags "-s -w -X main.releaseBuild=true"
else
    bash scripts/release-version.sh >/dev/null
    set --
fi
mkdir -p "$(dirname -- "$output")"

echo "Building fleetkite for ${target_goos}/${target_arch}..."
GOOS="${target_goos}" GOARCH="${target_arch}" go build "$@" -o "$output" ./cmd
echo "Build successful: $output"
echo "Reusable CLI tests: ${project_root}/examples/cli-tests/README.md"

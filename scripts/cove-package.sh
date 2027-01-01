#!/usr/bin/env bash
# Build and package the Cove extension: com.anastylosis.moansubs-<version>.zip,
# the name Cove's registry asks for, with extension.json at its root.
#
# Usage: scripts/cove-package.sh <version> [outdir]
#
#   version  release tag, with or without the leading "v"
#   outdir   defaults to ./dist-cove
#
# Needs the .NET 10 SDK and zip.
set -euo pipefail

if [ $# -lt 1 ]; then
	echo "usage: $0 <version> [outdir]" >&2
	exit 2
fi

VERSION="${1#v}"
OUTDIR="${2:-dist-cove}"
ID=com.anastylosis.moansubs

cd "$(dirname "$0")/.."
rm -rf "$OUTDIR"
mkdir -p "$OUTDIR"
OUTDIR="$(cd "$OUTDIR" && pwd)"

(cd cove && dotnet publish src -c Release -o "$OUTDIR/stage" -p:DebugType=none -p:Version="$VERSION")

# The tag is the only place a version is written, as with the Stash plugin.
sed -i "s/\"version\": \"0.0.0\"/\"version\": \"$VERSION\"/" "$OUTDIR/stage/extension.json"
grep -q "\"version\": \"$VERSION\"" "$OUTDIR/stage/extension.json"

cp LICENSE "$OUTDIR/stage/"
(cd "$OUTDIR/stage" && zip -qrX "../$ID-$VERSION.zip" .)
rm -rf "$OUTDIR/stage"
ls -1 "$OUTDIR"

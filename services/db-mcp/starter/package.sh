#!/usr/bin/env bash
# Build from one committed tree, even when the maintainer has local edits.
set -euo pipefail
if [[ $# != 1 ]]; then
  echo "usage: bash services/db-mcp/starter/package.sh NEW_OUTPUT_DIRECTORY" >&2
  exit 2
fi
root=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
commit=$(git -C "$root" rev-parse --verify 'HEAD^{commit}')
out=$1
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT

for file in README.md Makefile demo.sh .gitignore; do
  git -C "$root" show "$commit:services/db-mcp/starter/$file" > "$scratch/$file"
done
printf '%s\n' "$commit" > "$scratch/SOURCE_COMMIT"
archive=db-mcp-starter.tar.gz
git -C "$root" -c tar.umask=0022 archive --format=tar --prefix=db-mcp-starter/ \
  --add-file="$scratch/README.md" --add-file="$scratch/Makefile" --add-file="$scratch/demo.sh" \
  --add-file="$scratch/.gitignore" --add-file="$scratch/SOURCE_COMMIT" \
  "$commit" -- LICENSE services/db-mcp local/docker-compose.db-mcp.yml local/bootstrap/db-mcp \
  ':(exclude)services/db-mcp/starter' | gzip -n > "$scratch/$archive"
(cd "$scratch" && shasum -a 256 "$archive" > "$archive.sha256")
mkdir "$out"
cp "$scratch/$archive" "$scratch/$archive.sha256" "$out/"
cat "$out/$archive.sha256"

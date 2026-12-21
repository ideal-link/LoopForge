#!/usr/bin/env bash
# Package an already compiled Linux amd64 binary. Never send the checkout
# (including local deployment credentials) to the Docker builder.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
binary=${1:?provide the compiled agentflow binary}
rev=${2:?provide the 40-character source revision}
[[ $rev =~ ^[0-9a-f]{40}$ && -s $binary ]]
base=local/loopforge-runtime:compact-v1
tag=local/loopforge:compact-${rev:0:12}
[[ $(docker image inspect -f '{{len .RootFS.Layers}}' "$base") == 2 ]]
if docker image inspect "$tag" >/dev/null 2>&1; then
    echo "Release $tag already exists. Use a new revision." >&2
    exit 1
fi
# Compare BuildKit records around this build. Shared runtime layers stay
# referenced by the Docker images. Do not prune the host's whole cache.
export LC_ALL=C
cache_ids() {
    docker buildx du --format '{{.ID}} {{.Description}}' |
      awk '/ local source for (context|dockerfile)$/ || / COPY app\/ \/app\/$/ {print $1}' | sort -u
}
before=$(cache_ids)
tmp=$(mktemp -d)
trap 'rm -r -- "$tmp"' EXIT
install -Dm755 "$binary" "$tmp/app/bin/agentflow"
printf '%s\n' "$rev" >"$tmp/app/loopforge-commit"
docker build --pull=false -f "$here/Dockerfile" -t "$tag" \
  --build-arg REVISION="$rev" --build-arg BUILD_DATE="$(date -u +%FT%TZ)" "$tmp"
[[ $(docker image inspect -f '{{len .RootFS.Layers}}' "$tag") == 3 ]]
docker run --rm --network none --entrypoint sh "$tag" -ec '
  test -x /app/bin/agentflow
  test -s /app/bin/library_extract.py
  test -x /usr/local/bin/agy.native
  test "$(cat /app/loopforge-commit)" = "$1"
  codex --version
  agy --version
  for tool in bwrap pdftotext docker python3; do command -v "$tool"; done
' sh "$rev"
after=$(cache_ids)
mapfile -t created < <(comm -13 <(echo "$before") <(echo "$after"))
# Multiple new COPY steps indicate concurrent builds. Leave their cache alone.
if (( ${#created[@]} <= 4 )); then
    for id in "${created[@]}"; do
        [[ $id =~ ^[a-z0-9]+$ ]] || continue
        docker buildx prune --force --all --filter "id=$id" >/dev/null
    done
fi
echo "$tag"

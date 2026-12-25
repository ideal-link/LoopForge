#!/usr/bin/env bash
# Package the compiled platform and matching helpers. Never send the checkout
# (including local deployment credentials) to the Docker builder.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
binary=${1:?provide the compiled agentflow binary}
rev=${2:?provide the 40-character source revision}
[[ $rev =~ ^[0-9a-f]{40}$ && -s $binary ]]
version=$(sed -nE 's|^[[:space:]]*image: .*ghcr.io/tencent/loopforge:([0-9]+\.[0-9]+\.[0-9]+)\}$|\1|p' "$here/../../compose.yaml")
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "Missing Compose release pin" >&2; exit 1; }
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
install -Dm644 "$here/../../scripts/library_extract.py" "$tmp/app/bin/library_extract.py"
for helper in agentflow-mcp loopforge-account agentflow-{runner,gate-mcp}-{linux,darwin}-{amd64,arm64}; do
    src="$(dirname "$binary")/$helper"
    [[ -s $src ]] || { echo "Missing release helper: $helper" >&2; exit 1; }
    install -Dm755 "$src" "$tmp/app/bin/$helper"
done
printf '%s\n' "$rev" >"$tmp/app/loopforge-commit"
# Fingerprint only the immutable runtime. No toolchain scan at sandbox startup.
runtime=$(docker image inspect -f '{{.Id}}' "$base")
digest=$(docker run -i --rm --network none --read-only --entrypoint python3 "$runtime" -B - < "$here/../../scripts/toolchain_digest.py")
[[ $digest =~ ^[0-9a-f]{64}$ ]]
printf '%s\n' "$digest" >"$tmp/app/loopforge-toolchain.sha256"
docker build --pull=false -f "$here/Dockerfile" -t "$tag" \
  --label "io.loopforge.toolchain=tc-v1-$digest" --build-arg RELEASE_VERSION="$version" --build-arg REVISION="$rev" --build-arg BUILD_DATE="$(date -u +%FT%TZ)" "$tmp"
[[ $(docker image inspect -f '{{len .RootFS.Layers}}' "$tag") == 3 ]]
[[ $(docker image inspect -f '{{range .RootFS.Layers}}{{println .}}{{end}}' "$tag" | sed -n '1,2p') == "$(docker image inspect -f '{{range .RootFS.Layers}}{{println .}}{{end}}' "$runtime")" ]]
docker run --rm --network none --entrypoint sh "$tag" -ec '
  test "$(cat /app/loopforge-toolchain.sha256)" = "$3"
  test -x /app/bin/agentflow
  test -s /app/bin/library_extract.py
  test -x /usr/local/bin/agy.native
  test "$(cat /app/loopforge-commit)" = "$1"
  test "$LOOPFORGE_RELEASE_VERSION" = "v$2"
  test "$LOOPFORGE_BROWSER_RELEASE_IMAGE" = "ghcr.io/tencent/loopforge:browser-$2"
  codex --version
  agy --version
  for tool in bwrap pdftotext docker python3; do command -v "$tool"; done
' sh "$rev" "$version" "$digest"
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

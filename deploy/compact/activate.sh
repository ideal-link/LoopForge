#!/usr/bin/env bash
# Activate a tested app-only update on this Compose deployment.
set -euo pipefail
cd "$(dirname "$0")/../.."
config=compose.override.yaml
exec 9<deploy/compact
flock -n 9 || exit 1
new=${1:?provide the compact image tag}
[[ $new =~ ^local/loopforge:compact-[0-9a-f]{12}$ ]]
[[ $(docker image inspect -f '{{index .Config.Labels "io.loopforge.compact.release"}}' "$new") == 1 ]]
compose=(docker compose --profile platform)
platform=$("${compose[@]}" ps -q platform)
old=$(docker inspect -f '{{.Config.Image}}' "$platform")
[[ $old =~ ^local/loopforge:[a-z0-9-]+$ && $old != "$new" ]]
[[ $(docker image inspect -f '{{.Id}}' "$old") == "$(docker inspect -f '{{.Image}}' "$platform")" ]]
[[ -f $config && ! -L $config ]]
before=$(mktemp .lf-config.XXXXXXXX)
after=$(mktemp .lf-config.XXXXXXXX)
trap 'unlink "$before"; if [[ -f $after ]]; then unlink "$after"; fi' EXIT
cp -p "$config" "$before"
cp -p "$config" "$after"
python3 - "$after" "$old" "$new" <<'PY'
import pathlib,re,sys
path,old,new=sys.argv[1:]
p=pathlib.Path(path)
s=p.read_text()
for key in ("image","LOOPFORGE_AGY_RUNTIME_IMAGE"):
    s,n=re.subn(r"(?m)^([ \t]*"+key+r":[ \t]+)"+re.escape(old)+r"$",lambda m:m[1]+new,s)
    if n!=1: raise SystemExit("Unexpected Compose setting: "+key)
# Follow the platform for deployments that pin the same local sandbox image.
s=re.sub(r"(?m)^([ \t]*AGENTFLOW_ISOLATED_IMAGE:[ \t]+)"+re.escape(old)+r"$",lambda m:m[1]+new,s)
p.write_text(s)
PY
docker compose -f compose.yaml -f "$after" --profile platform config -q
active=$("${compose[@]}" exec -T mysql sh -ec 'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql -uroot "$MYSQL_DATABASE" -NBr' <<'SQL'
SELECT (SELECT COUNT(*) FROM assistant_generations WHERE status='running')+
       (SELECT COUNT(*) FROM runs WHERE status='running')+
       (SELECT COUNT(*) FROM runner_tasks WHERE status IN ('queued','running','leased'));
SQL
)
if [[ $active != 0 || -n $(docker ps -q --filter name=^/lf-agy-) ]]; then
    echo "Active jobs, keeping $old" >&2
    exit 1
fi
start_platform() {
    "${compose[@]}" up -d --no-deps --pull never --wait --wait-timeout 120 platform
}
rollback() {
    trap - ERR
    cp -p "$before" "$config"
    start_platform
    exit 1
}
cmp "$before" "$config"
mv "$after" "$config"
trap rollback ERR
start_platform || rollback
id=$("${compose[@]}" ps -q platform)
test "$(docker inspect -f '{{.Image}}' "$id")" = "$(docker image inspect -f '{{.Id}}' "$new")"
docker exec "$id" sh -ec 'test "$LOOPFORGE_AGY_RUNTIME_IMAGE" = "$1" && curl -fsS "http://127.0.0.1:8080/api/health?ready=1" >/dev/null' sh "$new"
trap - ERR
echo "Serving $new, rollback $old"
# During migration the rollback image was packaged separately.
[[ $old == local/loopforge:compact-* ]] || exit 0
# Only remove older tags produced by this builder. Leave in-use releases alone.
while read -r tag; do
    [[ $tag =~ ^local/loopforge:compact-[0-9a-f]{12}$ && $tag != "$new" && $tag != "$old" ]] || continue
    [[ -z $(docker ps -aq --filter ancestor="$tag") ]] || continue
    docker image rm "$tag"
done < <(docker image ls --filter label=io.loopforge.compact.release=1 --format '{{.Repository}}:{{.Tag}}')

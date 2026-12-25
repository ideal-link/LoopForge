# Arguments are passed as data. All commands run inside the offline container.
set -eu
export TURBO_TELEMETRY_DISABLED=1 NEXT_TELEMETRY_DISABLED=1
if [ "$LF_MANAGER" = npm ]; then
  npm ci --offline --no-audit --no-fund || exit 41
  npm run build --if-present || exit 42
  exit 0
fi
cd /app
if [ "$LF_MANAGER" = pnpm ]; then
  mkdir /app/.lf-pnpm
  trap 'rm -rf /app/.lf-pnpm' EXIT
  tar xzf /packages/pnpm.tgz -C /app/.lf-pnpm --strip-components=1
  export PATH="/app/.lf-pnpm/bin:$PATH" npm_config_manage_package_manager_versions=false
  ln -s /app/.lf-pnpm/bin/pnpm.cjs /app/.lf-pnpm/bin/pnpm
  # Only exact tarball paths in the pinned lock are served over container loopback.
  node -e '
    const fs=require("node:fs"), routes=require("/packages/registry.json");
    require("node:http").createServer((req,res)=>{
      const key=decodeURI(req.url.split("?")[0]);
      if (!Object.hasOwn(routes,key)) return res.writeHead(404).end();
      fs.createReadStream("/packages/"+routes[key]).pipe(res);
    }).listen(49123,"127.0.0.1",()=>fs.writeFileSync("/tmp/ready","ok"));' &
  pid=$!
  for i in 1 2 3 4 5; do [ ! -f /tmp/ready ] || break; sleep 1; done
  pnpm install --frozen-lockfile --registry=http://127.0.0.1:49123/ --fetch-retries=0 --store-dir=/app/node_modules/.pnpm-store || exit 41
  kill "$pid" || true
else
  npm ci --offline --no-audit --no-fund || exit 41
fi
if [ -f turbo.json ] && [ -x node_modules/.bin/turbo ]; then
  node_modules/.bin/turbo run build --filter="./$LF_ROOT" --concurrency=1 || exit 42
elif [ "$LF_MANAGER" = pnpm ]; then
  pnpm --filter "./$LF_ROOT..." --if-present run build || exit 42
else
  npm run build --workspace="./$LF_ROOT" --if-present || exit 42
fi

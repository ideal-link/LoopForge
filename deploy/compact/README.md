# Compact platform releases

Use these scripts on a Linux amd64 Compose installation with the guarded
AGY runtime, local Docker and a MySQL service. The normal project Dockerfile
remains the full source build. This path packages updates to the platform
binary, its embedded web files and the matching Go helpers. It reuses the
installed CLI tools and Python. The release version and browser image tag
come from the platform image pin in compose.yaml.

## Bootstrap or replace the runtime

Choose a trusted platform image with all the desired helpers, the AGY guard,
and no private data in its image filesystem. Verify the versions and labels
in runtime.Dockerfile against that image. Build from the image itself, never
from a live container. Allow disk space for the new runtime alongside the old
one until validation is complete.

```sh
docker build --pull=false --build-arg SOURCE="$SOURCE_IMAGE" \
  -t local/loopforge-runtime:compact-v1 - < deploy/compact/runtime.Dockerfile
```

The intermediate stage removes the old executable and revision. Only the
merged filesystem is copied into the runtime. Keep this local image for
subsequent releases. When updating tool versions, use a new runtime tag
in both the packaging Dockerfile and build.sh. Rebuild the runtime if
changing scripts installed outside the binary or system dependencies.

## Application update

Compile the platform and all helpers on Linux amd64 into one directory.
Run from the project root. The revision must identify the binary's sources.

```sh
npm --prefix chatbot ci --include=dev --no-audit --no-fund
npm --prefix chatbot run build
bash scripts/build-binaries.sh .local/bin
rev=$(git rev-parse HEAD)
deploy/compact/build.sh .local/bin/agentflow "$rev"
tag="local/loopforge:compact-$(printf %.12s "$rev")"
```

After staging the image and checking database compatibility, run
`deploy/compact/activate.sh "$tag"`. The override must name the same local
image on both the platform image and LOOPFORGE_AGY_RUNTIME_IMAGE lines.
If AGENTFLOW_ISOLATED_IMAGE also names that image, it follows the update.
The script checks for active tasks, updates the settings together,
recreates only the platform service and restores the prior configuration
if the readiness or image checks fail. It retains the previous compact
release. To roll back a compatible update, activate that tag again.
It never removes pre-migration images, running containers or volumes.

## Shared sandbox tools

The full and compact builders generate `/app/loopforge-toolchain.sha256`
from Node, npm packages (including CLI launchers), and relocatable Python.
The compact image also exposes the directory name in its
`io.loopforge.toolchain` label. An application rebuild with unchanged
tools reuses the existing read-only sandbox mount. If the copied layout
changes, update the digest schema in `scripts/toolchain_digest.py`.
Legacy images continue to use their revision directory.

For a single compact deployment, install `scripts/storage-maintenance.py`
as the host's loopforge-storage timer executable. Set
`LOOPFORGE_COMPACT_TOOLCHAINS=1` on that service and allow writes to
`$LOOPFORGE_DATA_DIR/cli/toolchain` in addition to the existing storage
paths. The timer needs host Docker and process visibility. All retained
compact images, explicit mounts and live process references protect their
keys. A published toolchain outside that set is retired after a day of
observed inactivity under the shared writer lock. The timer skips symlink
directories, unknown names and incomplete copies. Leave the option off
for non-compact hosts or data shared across Docker daemons.

Run `python3 -B scripts/test_toolchain_storage.py` for the digest and
retention checks.

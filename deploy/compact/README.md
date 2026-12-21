# Compact platform releases

Use these scripts on a Linux amd64 Compose installation with the guarded
AGY runtime, local Docker and a MySQL service. The normal project Dockerfile
remains the full source build. This path packages updates to the platform
binary and its embedded web files. It does not rebuild the CLI tools,
Python, browser, runners or gate helpers.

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
changing helpers, scripts installed outside the binary or system dependencies.

## Application update

Compile the platform binary for Linux amd64 using the existing release
process. Rebuild the chatbot assets before compilation if they changed.
Run from the project root. The revision must identify the binary's sources.

```sh
rev=$(git rev-parse HEAD)
deploy/compact/build.sh /path/to/agentflow "$rev"
tag="local/loopforge:compact-$(printf %.12s "$rev")"
```

After staging the image and checking database compatibility, run
`deploy/compact/activate.sh "$tag"`. The override must name the same local
image on both the platform image and LOOPFORGE_AGY_RUNTIME_IMAGE lines.
The script checks for active tasks, updates those two settings together,
recreates only the platform service and restores the prior configuration
if the readiness or image checks fail. It retains the previous compact
release. To roll back a compatible update, activate that tag again.
It never removes pre-migration images, running containers or volumes.

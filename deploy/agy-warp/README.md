# Platform AGY via WARP

This deployment targets Linux amd64 and the LoopForge Docker bridge
172.19.0.0/16. The host runs WARP in proxy mode at 127.0.0.1:40000.
Install proxy.json as /etc/loopforge-agy-warp.json and enable the supplied
systemd unit. Permit TCP 41080 only from this Docker subnet to its gateway.
The dedicated sing-box instance has a single SOCKS5 outbound. Keep its
address in sync with guard.c when changing the bridge.

Build the launcher with `gcc -O2 -static -s guard.c -o agy`. Install the
official binary as agy.native beside it in /usr/local/bin and in a versioned
directory below AGENTFLOW_RUNTIME_CLI_DIR. Use AGENTFLOW_AGY_BIN for the
native launcher and LOOPFORGE_AGY_DOCKER_GUARD for the read-only mounted
launcher in Docker workspaces. Keep these binaries out of Git. Upgrade
both copies together. CLI self-updates are disabled.

Verify with agy usage --json, agy models and a short platform chat. Check
the host proxy journal for outbound/socks[warp] and capture connection
metadata in the container network namespace. Stopping just the dedicated
service in a test environment should make quota requests fail without
direct retries. Restore that service before serving users.

The launcher restricts TCP connect destinations to the proxy, local IPC
and the selected internal MCP relay. It denies UDP sockets including QUIC
and DNS. It requires seccomp notification, pidfd and process_vm_readv.
The checks cover ordinary CLI behavior and inherited subprocesses. They
are not a security boundary against deliberate evasion, privileged users,
independent MCP services, or separately launched executables. A long-lived
child that outlives its CLI loses the notification listener.

## Platform CLI runtime

Build the workspace command launcher with
`gcc -O2 -static -s -DLOOPFORGE_AGY_SHELL guard.c -o agy-shell`.
Install it alongside the mounted guard at `$LOOPFORGE_AGY_DOCKER_GUARD-shell`.
Configure the owner through LOOPFORGE_PLATFORM_CODEX_OWNER. Platform AGY follows
the same project grants and personal project access rules as platform Codex.
Use an account and plan that permit the intended access.

Set LOOPFORGE_PLATFORM_AGY_HOME to /data/platform-agy and
LOOPFORGE_AGY_RUNTIME_VOLUME to the named Docker volume mounted at /data.
Use the guarded official CLI to log in under this home. Set
LOOPFORGE_AGY_RUNTIME_IMAGE to a trusted local image containing Python 3,
the guard and the official CLI. Docker must support volume subpaths.
Configure the conversation Docker network and the platform relay hostname
as for the existing AGY gateway.

The CLI container runs headless with its own login directory and a
scope-specific conversations directory under platform-agy-sessions.
It has no project mounts. Platform tools use the internal MCP relay.
Workspace commands run through workspace_exec in the existing Docker
sandbox. Chat commands go through the native approval endpoint. Custom
startup flags and workspace-provided stdio servers are excluded from
the credentialed runtime. The CLI needs write access to its own state
for normal login renewal. Never mount /data into an agent workspace.

# Encrypted workspace checkpoints

## Local disk mode

Use this mode to keep workspace saves and restores independent of cloud availability. The platform socket and database manifest format stay the same. The local service only accepts Unix sockets and has no external network access. A separate artifact archive may still serve individual large files from Drive.

Install the socket and service template as described below. Local mode needs Python 3, age and the local identity and recipient, with no rclone configuration required. Before switching an existing instance, copy every encrypted object referenced by the current database into the local directory, then verify each decrypted size and SHA-256. Check the manifest list again while saves are idle. Never switch to an empty store when external manifests exist.

```sh
install -d -m700 /var/lib/loopforge/checkpoints
install -Dm755 local-checkpoint-bridge /usr/local/libexec/loopforge-checkpoint-local
install -Dm644 local-only.conf /etc/systemd/system/loopforge-checkpoint@.service.d/local-only.conf
systemctl daemon-reload
systemctl enable --now loopforge-checkpoint.socket
```

Test both a new write and a restore to an empty directory through the socket. Each object is named `<archive_id>.age`. Back up the local directory with the matching database and keep the decryption key safe. Existing Drive copies are unchanged. Later writes remain local. Check disk space and account for unreferenced versions when planning retention. Copy and verify all current objects before switching backends in either direction.

## Optional Google Drive mode

The optional Linux bridge uses a private Unix socket and one systemd service per transfer. Only the host needs rclone, Python 3 and age. Do not put credentials, key material or the socket inside a checkout, a runner, an agent sandbox or a published directory.

1. Configure a private rclone remote named `lfdrive` in `/etc/loopforge-drive/rclone.conf`. Use a dedicated archive directory. The service defaults to `lfdrive:LoopForge/Checkpoints-v1`. Override `CHECKPOINT_REMOTE` with a systemd drop-in if needed.
2. Install a private age identity as `/etc/loopforge-drive/restore.agekey` and its public recipient as `/etc/loopforge-drive/recipient`. Use root-owned files with mode 0600 and directory mode 0700. Keep a separate protected recovery copy of the private key and database. Changing keys or remote directories without migrating older objects can prevent recovery.
3. Install the bridge from this directory.

```sh
install -Dm755 checkpoint-bridge /usr/local/libexec/loopforge-checkpoint
install -m644 loopforge-checkpoint.socket loopforge-checkpoint@.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now loopforge-checkpoint.socket
```

4. Add the following settings to the existing platform service. Merge them with existing volumes and environment variables. The platform must be able to open the root-only socket. Check the service after a reboot.

```yaml
services:
  platform:
    volumes:
      - /run/loopforge-checkpoints:/run/loopforge-checkpoints:ro
    environment:
      LOOPFORGE_CHECKPOINT_SOCKET: /run/loopforge-checkpoints/bridge.sock
```

Local platform workspaces use the bridge from 128 MiB compressed or above the legacy 2 GiB expanded budget. Limits are 4 GiB compressed, 8 GiB expanded and 100,000 entries. Smaller archives keep database storage. Remote runner RPC limits are unchanged. Capture needs temporary disk space for one compressed file. Restore uses a private staging tree. Allow up to 13 minutes for a save including verification.

After upload the platform downloads and verifies the plaintext SHA-256 and length. Only the current workspace lease can publish the new manifest. A failed transfer leaves the previous manifest and checkout available. The usual idle cleanup still applies after a verified save. A DB manifest with `archive_id` starting with `ext1-` and zero chunks points to `<archive_id>.age`. Restore checks the digest and unpacks into a temporary directory before making the files visible. Keep the bridge enabled as long as any external manifests exist. Older releases cannot restore those manifests.

Cloud files are independent archives. Superseded versions, interrupted uploads and deleted tasks can leave unreferenced objects. Account for any historical database backups and active transfers before retiring old versions. Recovery requires the corresponding database manifest and age identity. Test restoration to an empty directory before freeing any original files.

## Local checkpoint retention and bounded Drive backup

The platform retires a delivered conversation's snapshot after the owner
session is gone, the workspace run is terminal and reclaimed, and the
database has no remaining session, task, child LOOP or active lease.
The issue, run history and delivered artifacts remain. A normal deleted
workspace loses its manifest and chunks in the run deletion transaction.
Archive headers omit timestamps so a restore alone does not force a new
version.

On a single local-only checkpoint host with MySQL and an existing
`lfdrive:LoopForge/Checkpoints-v1` remote, run the independent host timer.
It copies only encrypted external objects. Chat startup, saving, and
restoring never wait for Drive. The timer keeps the latest external
snapshot per workspace, verifies new Drive copies, and moves superseded
copies to Drive trash. Disappearing tracked checkpoint rows allow
collection on the next sweep. Replaced local objects and unknown orphan
objects get 24 hours from first observed absence. Only exact ext1 object
names are managed. Other backup and artifact directories are excluded.

Before a database backup that depends on external files, retain the encrypted
objects separately or list the needed archive IDs (one per line, no suffix)
in `/etc/loopforge-drive/checkpoint-pins` until the backup expires.
Protect the host index at `/var/lib/loopforge-checkpoint-retention`. Stop
the timer during database restore or backend migration. Check the full
manifest before rebuilding the index if the database identity changes.

Verify the MySQL container name, rclone config and dedicated folder before
installing. With the socket in local-only mode, use the following from
`deploy/drive` as root.

```sh
python3 -B test_checkpoint_retention.py
install -m755 checkpoint_retention.py /usr/local/libexec/loopforge-checkpoint-retention
install -m644 loopforge-checkpoint-retention.{service,timer} /etc/systemd/system/
systemctl daemon-reload
export CHECKPOINT_MYSQL=loopforge-mysql-1
/usr/local/libexec/loopforge-checkpoint-retention --index-only
/usr/local/libexec/loopforge-checkpoint-retention
systemctl enable --now loopforge-checkpoint-retention.timer
```

Without arguments the command previews the reconciliation. The service
uses `--apply` every 30 minutes, with a nonblocking lock and a fresh
manifest check before removal. It refuses duplicate Drive object names
or a changed database identity. On Drive errors inspect the service
journal and retry with `systemctl start loopforge-checkpoint-retention.service`.

## Optional large project assets

The asset socket is separate from the checkpoint store. It uses a crypt
remote over the same dedicated lfdrive account under LoopForge/Assets-v1.
Only immutable object keys, sizes, offsets and digests cross the Unix socket.
The host keeps the rclone credentials and crypt password. Back up the
password securely, along with Drive and the database. Never regenerate it
for an existing archive. An obscured rclone password is a secret.

From this directory on a host with an existing lfdrive configuration and
the socket directory mounted in the API container, install as root.

```sh
umask 077
test -e /etc/loopforge-drive/asset-password || openssl rand -hex 48 | rclone obscure - > /etc/loopforge-drive/asset-password
test -s /etc/loopforge-drive/asset-password
install -m755 asset-bridge /usr/local/libexec/loopforge-asset
install -m644 loopforge-asset.socket loopforge-asset@.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now loopforge-asset.socket
```

For each asset copy at least 16 MiB, the worker streams to Drive, reads
it back to check SHA-256, then updates its row before dropping the local
copy. Reads support byte ranges. Originals owned by conversations and
LOOP runs follow their own retention rules. Expired remote copies go to
Drive trash. Do not disable the socket while cloud rows are in use.

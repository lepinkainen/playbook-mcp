#!/usr/bin/env bash
#
# Deploy the built Linux binary to the remote server, atomically, and
# roll the systemd user service onto the new binary.
#
# Flow: resolve the final remote path, upload to <path>.new, verify the
# uploaded binary runs and reports the expected version, then rename it over
# the live binary. The rename is atomic on the remote filesystem, so nothing
# ever executes a half-written binary, and a stale process holding the old
# file open cannot fail the deploy (the upload creates a fresh inode).
#
# When configs/systemd/playbook.service exists locally and the remote has a
# systemd user manager, the deploy then installs the unit, validates the
# checkout with the NEW binary via -check, and restarts the service. A
# running daemon keeps the old inode until that restart, so a failed
# validation leaves the previous version serving. Without systemd (or before
# the first cutover) the deploy stops after the rename, as before.
#
# Usage:
#   scripts/publish.sh EXPECTED_VERSION BINARY
#
# Environment:
#   PUBLISH_DESTINATION  scp-style destination, e.g. user@host:bin/ or
#                        user@host:bin/playbook. A directory destination
#                        deploys as "playbook", the name the systemd unit
#                        runs. A file destination is used verbatim.
#
# EXPECTED_VERSION must be contained in what the uploaded binary prints for
# -version, and BINARY is the local artifact to upload. The task passes both,
# so the arch in the filename always matches what build-linux just produced.

set -euo pipefail

version="${1:?usage: publish.sh EXPECTED_VERSION BINARY}"
binary="${2:?usage: publish.sh EXPECTED_VERSION BINARY}"
: "${PUBLISH_DESTINATION:?PUBLISH_DESTINATION is not set}"

if [ ! -f "$binary" ]; then
  echo "no such binary: $binary (run: task build-linux)" >&2
  exit 1
fi

host="${PUBLISH_DESTINATION%%:*}"
dest="${PUBLISH_DESTINATION#*:}"

# Resolve the destination to an absolute remote path: expand a leading ~,
# anchor a relative path at $HOME (scp's default base), and drop any trailing
# slash. Pipe the probe to a remote POSIX sh over stdin so it runs regardless
# of the remote login shell (fish rejects sh assignment/case syntax). The
# local $dest is expanded here; remote expansions are escaped to survive to sh.
# shellcheck disable=SC2087 # client-side expansion of $dest is intentional
bin=$(ssh "$host" sh <<EOF
d='$dest'
case "\$d" in
  "~") d="\$HOME" ;;
  "~/"*) d="\$HOME/\${d#\~/}" ;;
  /*) ;;
  *) d="\$HOME/\$d" ;;
esac
d="\${d%/}"
test -d "\$d" && d="\$d/playbook"
echo "\$d"
EOF
)

if [ -z "$bin" ]; then
  echo "failed to resolve remote destination from PUBLISH_DESTINATION" >&2
  exit 1
fi

scp "$binary" "$host:$bin.new"

# playbook's -version prints "playbook <version> (<hash>, built <time>)", not
# a bare version, so match on containment rather than equality.
# shellcheck disable=SC2087 # client-side expansion of $bin/$version is intentional
ssh "$host" sh <<EOF
chmod +x '$bin.new' \
  && actual=\$('$bin.new' -version) \
  && case "\$actual" in *'$version'*) true ;; *) false ;; esac \
  && mv -f '$bin.new' '$bin' \
  && echo "deployed \$actual to $bin" \
  || { rm -f '$bin.new'; echo "publish failed (got '\$actual', want to contain '$version')" >&2; exit 1; }
EOF

unit="configs/systemd/playbook.service"
if [ ! -f "$unit" ]; then
  echo "no $unit in the repo; binary-only deploy done"
  exit 0
fi

if ! ssh "$host" 'command -v systemctl >/dev/null 2>&1'; then
  echo "remote has no systemctl; binary-only deploy done"
  exit 0
fi

ssh "$host" 'mkdir -p .config/systemd/user'
scp "$unit" "$host:.config/systemd/user/playbook.service"

# Validate the checkout with the new binary before restarting: on failure the
# running daemon keeps serving the old inode. Non-interactive ssh may lack
# the session-bus environment, so set it explicitly; lingering is enabled, so
# the user manager is running. -root is not passed explicitly: sourcing the
# env file (the same one EnvironmentFile= points the unit at) sets
# PLAYBOOK_ROOT, which the binary's own flag default already falls back to.
# shellcheck disable=SC2087 # client-side expansion of $bin is intentional
ssh "$host" sh <<EOF
set -e
export XDG_RUNTIME_DIR="/run/user/\$(id -u)"
export DBUS_SESSION_BUS_ADDRESS="unix:path=\$XDG_RUNTIME_DIR/bus"
set -a
. "\$HOME/.config/playbook/env"
set +a

if ! '$bin' -check; then
  echo "llm-shared root invalid for the new binary; NOT restarting playbook" >&2
  exit 1
fi

systemctl --user daemon-reload
systemctl --user enable playbook.service >/dev/null 2>&1 || true
systemctl --user restart playbook.service

if ! systemctl --user is-active --quiet playbook.service; then
  echo "playbook.service is not active after restart:" >&2
  journalctl --user -u playbook -n 20 --no-pager >&2 || true
  exit 1
fi
echo "playbook.service restarted and active"
EOF

#!/usr/bin/env bash
# Runs a real Minecraft server through everything that matters, in a throwaway
# folder on spare ports. Works on macOS, Linux, and Windows with Git Bash.
# Running it accepts the Minecraft EULA: https://aka.ms/MinecraftEULA
#
#   scripts/smoke.sh ./mcspawner [minecraft version]
set -euo pipefail

app=$1
version=${2:-}
root=$(mktemp -d)
if command -v cygpath >/dev/null; then root=$(cygpath -m "$root"); fi
export MCSPAWNER_ROOT=$root

fail() { echo "FAILED: $*" >&2; cat "$root/supervisor.log" >&2 || true; exit 1; }
expect() { # expect <text> <command...>
  local want=$1 out; shift
  out=$("$@" 2>&1) || true
  [[ $out == *"$want"* ]] || fail "'$*' said: $out"
  echo "ok: $want"
}
logged() { # logged <text> [world], allowing the server a moment to answer
  local log=$root/worlds/${2:-Smoke}/logs/latest.log
  for _ in {1..30}; do grep -qF -- "$1" "$log" && { echo "ok: $1"; return; }; sleep 0.2; done
  fail "the log never said: $1"
}
cleanup() { "$app" stop --all >/dev/null 2>&1 || true; sleep 1; rm -rf "$root" 2>/dev/null || true; }
trap cleanup EXIT

echo '{"eulaAccepted": true}' > "$root/config.json"
"$app" create Smoke $version
"$app" set Smoke server-ip 127.0.0.1 >/dev/null
"$app" set Smoke server-port 25597 >/dev/null
"$app" create Other $version
"$app" set Other server-ip 127.0.0.1 >/dev/null
expect "belongs to Smoke" "$app" set Other server-port 25597
"$app" set Other server-port 25598 >/dev/null

echo "-- two worlds start at the same time, on files neither has unpacked yet"
"$app" start Other > "$root/other.txt" 2>&1 &
expect "running: Smoke" "$app" start Smoke
wait $! || fail "Other didn't start: $(cat "$root/other.txt")"
expect "running: Other" "$app" status
expect "port 25597" "$app" status
expect "say which: Other, Smoke" "$app" stop
"$app" say --to Other "say only for other"
logged "only for other" Other
if grep -q "only for other" "$root/worlds/Smoke/logs/latest.log"; then fail "both worlds got the command"; fi
"$app" say --to Smoke "scoreboard objectives add probe dummy"
"$app" say --to Smoke "scoreboard players set marker probe 1"
expect "Backed up Smoke" "$app" backup Smoke
"$app" say --to Smoke "scoreboard players set marker probe 2"
"$app" say --to Smoke "scoreboard players get marker probe"
logged "marker has 2 [probe]"

echo "-- the supervisor dies while both are running"
pid=$(sed -n 's/.*supervisor started, pid \([0-9]*\).*/\1/p' "$root/supervisor.log" | tail -1)
if command -v taskkill >/dev/null; then taskkill //F //PID "$pid" >/dev/null; else kill -9 "$pid"; fi
sleep 1
expect "running: Smoke" "$app" status
expect "running: Other" "$app" status
expect "console unavailable" "$app" say --to Smoke list
expect "stopped: Smoke" "$app" stop Smoke
expect "running: Other" "$app" status
expect "running: Other" "$app" restart Other
expect "port 25598" "$app" status
expect "stopped: Other" "$app" stop
expect "nothing is running" "$app" stop

echo "-- the world was still saved"
expect "running: Smoke" "$app" start Smoke
"$app" say "scoreboard players get marker probe"
logged "marker has 2 [probe]"
expect "stopped" "$app" stop

echo "-- going back to the backup"
expect "Restored Smoke" "$app" restore Smoke "$("$app" backups Smoke | awk '/_manual/ {print $1; exit}')"
expect "running: Smoke" "$app" start Smoke
"$app" say "scoreboard players get marker probe"
logged "marker has 1 [probe]"
expect "stopped" "$app" stop

echo "-- deleting the world and bringing it back"
expect "Deleted Smoke" "$app" delete Smoke --yes
expect "Smoke  (" "$app" deleted
expect "Restored Smoke" "$app" undelete Smoke
expect "running: Smoke" "$app" start Smoke
"$app" say "scoreboard players get marker probe"
logged "marker has 1 [probe]"
expect "stop Smoke before deleting" "$app" delete Smoke --yes
expect "running: Other" "$app" start Other
"$app" stop --all || fail "couldn't stop both"
expect "nothing is running" "$app" stop
echo "PASSED"

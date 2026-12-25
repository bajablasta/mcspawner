#!/usr/bin/env bash
# Runs a real Fabric server with the Cobblemon modpack in a throwaway folder on
# a spare port, and moves it to another version. Works like smoke.sh, and
# running it accepts the Minecraft EULA too: https://aka.ms/MinecraftEULA
#
#   scripts/smoke-mods.sh ./mcspawner
set -euo pipefail

app=$1
pack=cobblemon-fabric old=1.8.3 new=1.8.4
root=$(mktemp -d)
if command -v cygpath >/dev/null; then root=$(cygpath -m "$root"); fi
export MCSPAWNER_ROOT=$root
world=$root/worlds/Mon

fail() { echo "FAILED: $*" >&2; cat "$root/supervisor.log" >&2 || true; tail -40 "$world/logs/latest.log" >&2 || true; exit 1; }
expect() { # expect <text> <command...>
  local want=$1 out; shift
  out=$("$@" 2>&1) || true
  [[ $out == *"$want"* ]] || fail "'$*' said: $out"
  echo "ok: $want"
}
logged() { # logged <text>, allowing the server a moment to answer
  for _ in {1..50}; do grep -qF -- "$1" "$world/logs/latest.log" && { echo "ok: $1"; return; }; sleep 0.2; done
  fail "the log never said: $1"
}
until_logged() { # until_logged <text> <command>, repeating it while that part of the world is still loading
  for _ in {1..30}; do
    "$app" say "$2"
    for _ in {1..5}; do grep -qF -- "$1" "$world/logs/latest.log" && { echo "ok: $1"; return; }; sleep 0.2; done
  done
  fail "the log never said: $1"
}
cleanup() { "$app" stop --all >/dev/null 2>&1 || true; sleep 1; rm -rf "$root" 2>/dev/null || true; }
trap cleanup EXIT

echo '{"eulaAccepted": true}' > "$root/config.json"
expect "Created Mon. Added Cobblemon Official" "$app" create --pack $pack Mon $old
"$app" set Mon server-ip 127.0.0.1 >/dev/null
"$app" set Mon server-port 25596 >/dev/null
"$app" set Mon memory 4096 >/dev/null
expect "version $old, for Minecraft 1.21.1" "$app" invite Mon

echo "-- the server runs with its mods, and keeps what's in the world"
expect "running: Mon" "$app" start Mon
"$app" say "scoreboard objectives add probe dummy"
"$app" say "scoreboard players set marker probe 1"
"$app" say "forceload add 0 0" # the players' start can be far from here
until_logged "Changed the block at 0, 200, 0" "setblock 0 200 0 cobblemon:pc"
expect "stop Mon before" "$app" add-pack Mon $pack $new
expect "stopped: Mon" "$app" stop

echo "-- settings that were changed here survive a new version of the modpack"
sums=$world/mcsm-pack-files.json
mine=config/craftpresence.json both=config/yosbr/config/enchdesc.json
echo "// my edit" >> "$world/$mine"
echo "// my edit" >> "$world/$both"
# These two versions have the same settings, so pretend the old one was different.
sed "s|\(\"$both\": \"\)........|\1deadbeef|" "$sums" > "$root/sums" && mv "$root/sums" "$sums"
expect "1 settings file changed both in this world and in the modpack: $both" "$app" add-pack Mon $pack $new
expect "version $old, for" "$app" invite Mon
expect "Kept 2 settings files" "$app" add-pack --keep Mon $pack $new
expect "version $new, for" "$app" invite Mon
[[ $(cat "$world/$mine" "$world/$both" | grep -c "my edit") = 2 ]] || fail "lost a changed setting"
"$app" backups Mon | grep -q before-mods || fail "there's no backup from before the change"

echo "-- one more mod, and then both versions of everything still run"
expect "Added Waystones" "$app" add-mod Mon waystones
expect "Waystones" "$app" invite Mon
expect "running: Mon" "$app" start Mon
"$app" say "scoreboard players get marker probe"
logged "marker has 1 [probe]"
until_logged "the pc is still there" "execute if block 0 200 0 cobblemon:pc run say the pc is still there"
until_logged "Changed the block at 0, 201, 0" "setblock 0 201 0 waystones:waystone"
expect "stopped: Mon" "$app" stop
echo "PASSED"

# mcspawner

A small terminal app for running Minecraft Java worlds as a server on this PC.

```powershell
go build -o mcspawner.exe .
.\mcspawner.exe          # open the interface
.\mcspawner.exe help     # commands for scripts
```

- **Quitting doesn't stop the game.** A background supervisor owns the server and
  exits by itself once the server is stopped and the interface is closed.
- **Files** live in `C:\MinecraftServer`: `worlds\<name>`, plus shared downloads in
  `versions` and `java`. Set `MCSPAWNER_ROOT` to use another folder for trials.
- **Access:** new worlds use a whitelist containing only your account. To let a friend
  in, use Settings > Whitelist.
- **Downloads** come from Mojang and Adoptium and are checked against published checksums.

## Worlds and backups

- **Importing** copies a singleplayer world and never changes the original. It won't open
  a world in an older Minecraft version than it was saved with.
- **Switching** saves and stops the current world, backs it up, then starts the other one.
- **Backups** are zips in `backups\<name>`, with the 10 newest kept per world. They work while
  the world is running. Logs aren't included.
- **Restoring** needs the world stopped, and backs up its current state first. It also brings
  back that backup's settings, whitelist and Minecraft version.

- **Exporting** copies a world to Singleplayer under a name that isn't taken. The copies
  don't stay in sync.
- **Updating** (settings > Minecraft version) needs the world stopped and backs it up first.
  Once Minecraft has opened the world in the newer version, that backup is the only way back.

## Settings

Changes to a running world apply after a restart. `Default game mode` only affects players
who haven't joined that world before.

## Status

Done: supervisor, console, worlds, backups, export, settings and version updates.
Next: start at login, with an optional default world.

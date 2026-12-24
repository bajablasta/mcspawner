# mcspawner

A small terminal app for running Minecraft Java worlds as servers on your own
computer, so you and your friends can join from anywhere.

<p align="center">
  <img src="docs/images/home.svg" width="640" alt="mcspawner's main screen. A world called Cozy Valley is running with 2 players, with the addresses to join it, a list of four worlds, and the available keys.">
</p>

- Create worlds, or import and export singleplayer ones
- Start, stop and switch worlds, with a live console
- Back up while people are playing, and restore
- Change settings, manage the whitelist, and update Minecraft versions safely

Runs on **Windows, macOS and Linux**, on Intel/AMD and ARM.

| Live console | World settings |
|---|---|
| <img src="docs/images/console.svg" alt="The console, showing players joining and chatting, and a command being run"> | <img src="docs/images/settings.svg" alt="Settings for a world, such as difficulty, whitelist, memory and Minecraft version"> |

## Get started

1. [Install mcspawner](docs/install.md)
2. [Let yourself and friends join from anywhere](docs/playing-together.md)

## Good to know

- **Quitting doesn't stop the game.** A background process looks after the server. It
  exits by itself once the server is stopped and the app is closed.
- **The computer has to be on and awake** for anyone to play.
- **Whitelist:** new worlds only let you in until you add others.
- **Importing** copies a singleplayer world and never changes the original.
- **Updating** backs up the world first. Once Minecraft has opened a world in a newer
  version, that backup is the only way back.
- **Backups** are zips, with the 10 newest kept per world. They're on the same drive as
  your worlds, so copy important ones somewhere else too. Restoring also brings back
  that backup's settings, whitelist and Minecraft version.
- **Deleting** a world makes a final backup and keeps its others. Press `n` to bring it back.
  To remove it for good, delete its folder from `backups` too.
- **Java** is downloaded for you and kept separate from any Java you have installed.
  Downloads come from Mojang and Adoptium and are checked against published checksums.

## Where things are

| | Windows | macOS and Linux |
|---|---|---|
| Worlds, backups, downloads | `C:\MinecraftServer` | `~/MinecraftServer` |

Set `MCSPAWNER_ROOT` to use another folder. `mcspawner help` lists commands for scripts.

## Development

```sh
go test ./...
go build -o mcspawner .              # mcspawner.exe on Windows
scripts/smoke.sh ./mcspawner         # runs a real server in a throwaway folder
```

After changing how a screen looks, redraw the pictures above:

```sh
MCSPAWNER_SCREENSHOTS=1 go test ./internal/tui -run TestScreenshots
```

Next: several servers at once, and starting at sign-in.

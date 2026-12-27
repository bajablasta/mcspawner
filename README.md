# mcspawner

<img src="docs/images/logo.svg" width="96" alt="mcspawner's logo, a spotted egg">

A small terminal app for running Minecraft Java worlds as servers on your own
computer, so you and your friends can join from anywhere.

<p align="center">
  <img src="docs/images/home.svg" width="640" alt="mcspawner's main screen. Two of four worlds are running. The selected one, Cozy Valley, has 2 players, with the addresses to join it and the available keys.">
</p>

- Create worlds, or import and export singleplayer ones
- Run several worlds at once, each with a live console and an address that never changes
- Back up while people are playing, and restore
- Change settings, manage the whitelist, and update Minecraft versions safely
- Search for Fabric mods and modpacks and play with them

Runs on **Windows, macOS and Linux**, on Intel/AMD and ARM.

| Live console | World settings |
|---|---|
| <img src="docs/images/console.svg" alt="The console, showing players joining and chatting, and a command being run"> | <img src="docs/images/settings.svg" alt="Settings for a world, such as difficulty, whitelist, memory and Minecraft version"> |

## Get started

1. [Install mcspawner](docs/install.md)
2. [Let yourself and friends join from anywhere](docs/playing-together.md)
3. [Play with mods](docs/mods.md)

## Good to know

- **Quitting doesn't stop the game.** A background process looks after your worlds. It
  exits by itself once they're all stopped and the app is closed.
- **Every world keeps its own port**, so the address your friends saved goes on working. The
  first world gets 25565, the next 25566, and so on. A deleted world's port stays reserved
  in case you bring it back.
- **Memory:** each world can use up to 4 GB unless you change it. mcspawner warns you before
  the running worlds could need more than the computer has.
- **The computer has to be on and awake** for anyone to play.
- **After a restart:** run `mcspawner autostart on` once, and the worlds that were running
  start again when you sign in. Stopped ones stay stopped. `autostart off` turns this off.
- **Versions:** Minecraft 1.7.10 and newer, snapshots included.
- **Icons:** a world gets a random block with a mob's face on it as its picture,
  taken from the Minecraft installed on the computer. Without one, it gets an egg in random colours in the multiplayer menu.
  `mcspawner icon <world>` picks another, and Icon in a world's settings gives you a random egg, a mob and block of your choosing, or a picture of your own. The selected world's picture is also shown in mcspawner itself, and `mcspawner egg` draws a random egg just for fun. For your own, give it a PNG, JPEG or GIF, or save a 64×64 picture as
  `server-icon.png` in the world's folder.
- **Whitelist:** new worlds only let you in until you add others.
- **Importing** copies a singleplayer world and never changes the original.
- **Updating** backs up the world first. Once Minecraft has opened a world in a newer
  version, that backup is the only way back.
- **Backups** are zips, with the 10 newest kept per world. They're on the same drive as
  your worlds, so copy important ones somewhere else too. Restoring also brings back
  that backup's settings, whitelist and Minecraft version, but not an older port.
- **Deleting** a world makes a final backup and keeps its others. Press `n` to bring it back.
  To remove it for good, delete its folder from `backups` too.
- **A world marked "damaged"** has a broken settings file. Press `b` to restore a backup.
- **Java** is downloaded for you and kept separate from any Java you have installed.
  Downloads come from Mojang and Adoptium, and mods from Fabric and Modrinth. All are checked
  against published checksums.

## Where things are

| | Windows | macOS and Linux |
|---|---|---|
| Worlds, backups, downloads | `C:\MinecraftServer` | `~/MinecraftServer` |

Set `MCSPAWNER_ROOT` to use another folder. `mcspawner help` lists commands for scripts.

Want to work on mcspawner itself? See [Development](docs/development.md).

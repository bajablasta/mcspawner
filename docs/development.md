# Development

You need [Go](https://go.dev/dl/), plus Bash for the end-to-end test. On Windows, Git Bash works.

## Build and test

```sh
go test ./...
go build -o mcspawner .              # mcspawner.exe on Windows
scripts/smoke.sh ./mcspawner         # runs a real server in a throwaway folder
scripts/smoke.sh ./mcspawner 1.12.2  # the same on an old version
scripts/smoke-mods.sh ./mcspawner    # the same with the Cobblemon modpack
```

The end-to-end tests download Minecraft and Java, and running them accepts the
[Minecraft EULA](https://aka.ms/MinecraftEULA). GitHub runs all of this on Windows, macOS and
Linux after every push, and tests the installers too.

To try a build without touching your real worlds, set `MCSPAWNER_ROOT` to an empty folder.

## Redraw the pictures in the docs

They're drawn from the real screens with made-up worlds. After changing how a screen looks, run
this in Bash:

```sh
MCSPAWNER_SCREENSHOTS=1 go test ./internal/tui -run TestScreenshots
```

## Planned

- Moving worlds with mods to a newer Minecraft version
- Starting at sign-in

# Install mcspawner

You need:

- A computer that can stay on while people play, with about 4 GB of memory to spare
- **Minecraft: Java Edition** on every device that will play. Bedrock Edition (phones,
  tablets, consoles) can't join.
- [Go](https://go.dev/dl/) and [Git](https://git-scm.com/downloads), to build the app

You don't need to install Java or the Minecraft server. mcspawner downloads them.

## 1. Install

Open a terminal (PowerShell on Windows) and download the project:

```sh
git clone https://github.com/bajablasta/mcspawner.git
cd mcspawner
```

The repository is private for now, so Git will ask you to sign in to a GitHub account that has
access to it.

Then run the installer. It builds the app, adds it to your PATH if needed, and checks that it runs.

**Windows**

```powershell
powershell -ExecutionPolicy Bypass -File install.ps1
```

**macOS and Linux**

```sh
./install.sh
```

Open a **new** terminal and start the app from anywhere:

```sh
mcspawner
```

<details>
<summary><b>Windows blocks the app</b></summary>

Smart App Control can block programs that aren't signed, including ones you build yourself.
You'll find it in **Windows Security > App & browser control**. Turning it off removes that
protection for every app, and on many versions of Windows it can't be turned back on without
resetting Windows, so read what that page says first.
</details>

## 2. First run

The app asks you to accept the [Minecraft EULA](https://aka.ms/MinecraftEULA), then for your
Minecraft username. The username is how the server knows to let you in and make you an
operator. You're never asked for a password.

1. Press `n` to create a world or import a singleplayer one.
2. Press `s` to start it. The first start downloads what it needs.
3. In Minecraft, pick the version shown next to your world's name, then choose
   **Multiplayer > Add Server** and enter `localhost`.

If your system asks whether Java may accept incoming connections, allow it. Playing on the
same computer works either way, but other devices need it. On Windows, the question appears on this
computer's screen and can come up again for worlds on other Minecraft versions. If you missed it,
see [Windows Firewall](playing-together.md#windows-firewall).

## 3. Keep the computer awake

Players are disconnected if it goes to sleep.

- **Windows:** Settings > System > Power, and set sleep to **Never** while plugged in.
- **macOS:** in System Settings, search for "sleep" and prevent automatic sleeping while
  plugged in. A closed MacBook generally still sleeps.
- **Linux:** turn off automatic suspend in your desktop's power settings.

Next: [let people join from anywhere](playing-together.md).

## Update

In the `mcspawner` folder, run `git pull`, then run the installer again. You can leave the server
running. Close and reopen the app to use the new version.

## Uninstall

Stop the server, close the app, and delete `mcspawner` from `go/bin`. Your worlds and backups
stay in `C:\MinecraftServer` or `~/MinecraftServer` until you delete that folder yourself.

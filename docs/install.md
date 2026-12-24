# Install mcspawner

You need:

- A computer that can stay on while people play, with about 4 GB of memory to spare
- **Minecraft: Java Edition** on every device that will play. Bedrock Edition (phones,
  tablets, consoles) can't join.
- [Go](https://go.dev/dl/) and [Git](https://git-scm.com/downloads), to build the app

You don't need to install Java or the Minecraft server. mcspawner downloads them.

## 1. Build and install

Run this in a terminal (PowerShell on Windows), with this project's address in place of
`<repository URL>`:

```sh
git clone <repository URL> mcspawner
cd mcspawner
go install .
```

Then open a **new** terminal and run:

```sh
mcspawner
```

<details>
<summary><b>"mcspawner" isn't found</b></summary>

Go puts programs in a `go/bin` folder inside your home folder, which has to be on your PATH.

- **Windows:** the Go installer normally sets this up, so sign out and back in. Until
  then, run `& "$HOME\go\bin\mcspawner.exe"`.
- **macOS:** `echo 'export PATH="$HOME/go/bin:$PATH"' >> ~/.zshrc`, then open a new terminal.
- **Linux:** `echo 'export PATH="$HOME/go/bin:$PATH"' >> ~/.profile`, then sign out and back in.
</details>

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
3. In Minecraft, pick the version shown next to **Play with**, then choose
   **Multiplayer > Add Server** and enter `localhost`.

If your system asks whether Java may accept incoming connections, allow it. Playing on the
same computer works either way, but other devices need it.

## 3. Keep the computer awake

Players are disconnected if it goes to sleep.

- **Windows:** Settings > System > Power, and set sleep to **Never** while plugged in.
- **macOS:** in System Settings, search for "sleep" and prevent automatic sleeping while
  plugged in. A closed MacBook generally still sleeps.
- **Linux:** turn off automatic suspend in your desktop's power settings.

Next: [let people join from anywhere](playing-together.md).

## Update

Stop the server and close the app first. In the `mcspawner` folder:

```sh
git pull
go install .
```

## Uninstall

Stop the server, close the app, and delete `mcspawner` from `go/bin`. Your worlds and backups
stay in `C:\MinecraftServer` or `~/MinecraftServer` until you delete that folder yourself.

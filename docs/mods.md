# Mods and modpacks

Worlds can run on [Fabric](https://fabricmc.net), with mods and modpacks from
[Modrinth](https://modrinth.com). NeoForge, Forge and CurseForge aren't supported.

## Make a world from a modpack

1. Press `n` and choose **Create one from a modpack**.
2. Search for it, pick it, and choose the version your players have.
3. Name the world and check its settings. It starts with 6 GB of memory, and big modpacks can
   need more.

Only the mods a server needs are added. Players install the whole modpack in their own launcher, in
the same version.

<img src="images/modpacks.svg" width="560" alt="Modpacks matching cobblemon, with the Cobblemon Official Modpack for Fabric first. The NeoForge one is listed under Not for Fabric.">

## Add single mods

Choose **Fabric** as the type when you create a world, then press `m` on it to search. Whatever a mod
needs is added along with it. From the same screen you can turn mods off, change their version or
remove them. The world has to be stopped.

<img src="images/mods.svg" width="560" alt="The mods of a world called Monster Island: a modpack, one mod added by itself, and the mods from the modpack, with one of them turned off.">

**Taking a mod out can cost a world everything it added**, such as its blocks and items. A world that
has been played is backed up first.

Mods can do anything on this computer that you can, so only add ones you trust.

## Tell friends what to install

Press `m` and choose **What players need**. It writes a message with the modpack or mods, their exact
versions and the address, and copies it if your terminal allows that. `mcspawner invite "<world>"`
prints the same message.

<img src="images/invite.svg" width="560" alt="The message for friends. It says which modpack and extra mod to install, with links to the exact versions, and which address to join.">

You still have to share the computer with them and add them to the whitelist, as described in
[Add a friend](playing-together.md#add-a-friend).

## Update a modpack

A yellow line shows when there's a newer version for the world's Minecraft version. Nothing changes by
itself. Players have to change to the same version, so agree on a moment. Then press `m`, pick the
modpack and choose **Update**.

If you've changed a mod's settings, in the `config` folder inside the world's folder, they're kept. If
the modpack changed the same file too, you're asked which to use. Settings that the modpack no longer
has go away, unless you changed them. The same happens when you remove a modpack.

<img src="images/keep-settings.svg" width="560" alt="A question about two settings files that changed in the world and in the modpack, with the choices Keep mine and Use the modpack's.">

A world with mods stays on its Minecraft version.

## If a world with mods won't start

The message says which mods don't fit together, if Fabric could tell. Press `c` for the whole log. Turn
off the mod it names, or go back to an earlier backup with `b`.

Some modpacks aren't complete on Modrinth and want you to download more mods yourself. Those can't run
here until you put the missing files in the `mods` folder inside the world's folder.

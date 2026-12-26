# Play from anywhere, and add friends

[Tailscale](https://tailscale.com) connects your devices privately, wherever they are. You
don't have to open ports on your router or put your server on the public internet.

A friend needs two things to join, and both are up to you:

1. **A way to reach your computer**, through Tailscale
2. **A place on the world's whitelist**, in mcspawner

## Set up your own devices

Do this on the computer running mcspawner and on each device you play from, signing in to
the **same Tailscale account** every time.

- **Windows:** install it from [tailscale.com/download](https://tailscale.com/download/windows),
  then right-click its icon near the clock and choose **Log in**.
- **macOS:** install it from [tailscale.com/download](https://tailscale.com/download/mac) and
  follow the steps it shows.
- **Linux:** run these, then open the link it prints:

  ```sh
  curl -fsSL https://tailscale.com/install.sh | sh
  sudo tailscale up
  ```

**Turn on MagicDNS (recommended).** It gives your computer a name to join with, which is easier to
remember than a number. Networks created since October 2022 already have it on. To check, open the
[DNS page](https://console.tailscale.com/admin/dns) and choose **Enable MagicDNS** if it's offered.

Restart mcspawner and start a world. **Join away** shows how to reach it from your other devices:

```
Join away with Tailscale:
  my-pc.tail1234.ts.net
  100.64.123.123
```

Either one works. The first is the MagicDNS name, and the second is the plain address. If you only see
the number, MagicDNS is off or the name couldn't be looked up, and the number works just as well.
If it says **needs Tailscale**, Tailscale isn't connected on this computer. Connect it, then restart
mcspawner.

On your other device, use the same Minecraft version, choose **Multiplayer > Add Server** and enter
the name or the number.

Each world has its own address. The name only changes if you rename the computer in Tailscale. If it ends in a number like `:25566`,
that's part of it. Add every world you play on to Minecraft's server list once.

**So it doesn't stop working in a few months:** Tailscale normally makes each device sign in
again, every 180 days on new accounts. For the computer running your server, open the
[Machines page](https://console.tailscale.com/admin/machines), open the menu at the end of its
row, and choose **Disable key expiry**.

## Add a friend

### 1. Share your computer with them

Sharing gives a friend access to this one computer and none of your other devices.

1. On the [Machines page](https://console.tailscale.com/admin/machines), open the menu for the
   computer running mcspawner and choose **Share**.
2. Enter their email, or copy an invite link and send it to them. Anyone with the link can use
   it, so send it privately.

Your friend then:

1. Creates their own free Tailscale account and installs Tailscale on the device they play on.
2. Opens your invite and accepts it.

You could instead invite them to your Tailscale network as a user, but that makes them a
member of it, which is more than they need to play.

### 2. Add them to the whitelist

In mcspawner, select the world, press `e`, and choose **Whitelist > Add a player**. Enter their
Minecraft username. This works while the world is running.

Each world has its own whitelist, so repeat this for every world they should have.

### 3. Send them the details

- The world's **Join away** name or number, including the `:` and digits at the end if it has them.
  They need the whole name, ending in `.ts.net`, and MagicDNS on in their own Tailscale account. If
  the name doesn't work for them, send the number.
- The world's Minecraft version, shown next to its name in the **Worlds** list

They add the address under **Multiplayer > Add Server**, like you did.

## Limit friends to Minecraft (recommended)

Sharing lets a friend reach your computer, not only Minecraft. If it also runs other things,
such as file sharing or remote desktop, limit shared users to your worlds' ports. In the
[access controls](https://console.tailscale.com/admin/acls), use rules like these:

```json
"grants": [
  { "src": ["autogroup:member"], "dst": ["*"], "ip": ["*"] },
  { "src": ["autogroup:shared"], "dst": ["*"], "ip": ["tcp:25565-25574"] }
]
```

The first line keeps full access for you and anyone else in your own network. The second gives
people you've shared with your worlds and nothing else. It covers the ports of your first 10
worlds, so you don't have to change it for each new one.

Rules add up, so this **only works if no other rule is broader**. New accounts start with one that
allows everything (`"src": ["*"]`), so replace it. If you use tagged devices, they may need a rule
of their own. Before you save, keep a copy of your old rules in case you need them back. If you gave
a world a port outside that range, add it too.

**Check that it worked.** Ask your friend to join the game, then to try a port that should be blocked,
using one your computer really has open. On Windows, for example, file sharing uses 445:

```sh
nc -vz -w 5 100.x.y.z 445                     # macOS or Linux
Test-NetConnection 100.x.y.z -Port 445        # Windows PowerShell
```

The game should work and the other port should fail.

## Remove someone

- **From one world:** `e` > **Whitelist**, select them and confirm. It applies right away, and they
  stop being an operator if they were one.
- **From your computer entirely:** on the Machines page, open **Share** for your computer, then
  choose **Revoke invite** from the menu.

## Manage the server while you're away

mcspawner runs in a terminal, so anything that gives you a terminal on that computer will do,
including from a phone. The screens fit a narrow window. Closing the terminal doesn't stop the
server.

## If someone can't join

| What they see | What to check |
|---|---|
| "You are not whitelisted" | Add them to **this** world's whitelist, and check the spelling of their username |
| "Outdated client" or "Outdated server" | Their game has to use the world's version, shown in the **Worlds** list |
| "Connection timed out" or "refused" | Is the world running, the computer awake, and Tailscale connected on both ends? Did they accept your invite? If all that's fine, check the firewall, see below |
| "Unknown host" | They're using the MagicDNS name, but MagicDNS is off or Tailscale isn't connected on their device. Try the number instead |
| It works on the server's computer but nowhere else, or one world works and another doesn't | The firewall, see below |

### Windows Firewall

The first time a world uses a new version of Java, Windows asks on the server computer's own screen
whether to allow it. Until you choose **Allow**, the world runs normally but other devices can't
join. It's easy to miss if you started the world from another device, or if other windows cover it.

mcspawner downloads the Java each Minecraft version needs, so you may be asked again when you start
a world on a much older or newer version. It's once for each version of Java, not for each world.

**If the pop-up is still open,** choose **Allow** and join again. You don't need to restart the world.

**If it was closed or canceled,** Windows keeps blocking that Java and may not ask again. To allow it:

1. On the server's computer, search the Start menu for **Allow an app through Windows Firewall**.
2. Choose **Change settings** and find the Java entries. They may be called **java.exe** or
   **OpenJDK Platform binary**, and there can be several.
3. Select one and choose **Details** to see its folder. mcspawner's are in `C:\MinecraftServer\java`,
   in a folder named after the Java version.
4. Tick the entry, and both **Private** and **Public** next to it, then choose **OK**.

If there's no entry for it, restart the world and choose **Allow** when Windows asks.

### Firewall on macOS and Linux

- **macOS:** in System Settings > Network > Firewall, make sure incoming connections aren't
  blocked for **java**.
- **Linux:** if you use `ufw`, allow Minecraft over Tailscale only:

  ```sh
  sudo ufw allow in on tailscale0 to any port 25565:25574 proto tcp
  ```

  That covers your first 10 worlds.

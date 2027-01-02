<img src="images/server-checkup.png" alt="Server Checkup icon" width="96" align="right">

# Server Checkup (mos-server-checkup) for MOS

A plugin for [MOS](https://docs.mos-official.net/), the Modular Operating System for NAS (network-attached storage) and homelab servers. It is health monitoring with alerts: failing disks (SMART, NVMe), degraded or missing ZFS and Btrfs pools, stopped or unhealthy Docker containers, failed cron jobs, stopped UPS monitoring, a boot stick or memory that is nearly full, and installed plugins that are known to be outdated, vulnerable or rogue. Messages go through MOS's own notifications, so any channel set up there works.

## Why this plugin

MOS 0.6.4 notifies about disk temperatures, rising SMART counts, a pool that fails to mount, pool use and the UPS. It does not for a stopped container, a failed cron job, a ZFS pool that is degraded with all its disks still there, or a drive that fails its own health test. Such a fault stays unnoticed until something depends on it, for example a nightly copy that has failed for weeks.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/screenshot-1-dark.png">
  <img src="images/screenshot-1.png" alt="Server Checkup page: the count of findings, a failing disk and a stopped container, each with what to do">
</picture>

*Every finding says what happened, why it matters and what to do.*

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/screenshot-2-dark.png">
  <img src="images/screenshot-2.png" alt="List of sent messages, each marked open, solved or closed">
</picture>

*You see which problems are still open and which solved themselves.*

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/screenshot-3-dark.png">
  <img src="images/screenshot-3.png" alt="Settings: a switch and an explanation for each check">
</picture>

*Each check can be switched off; the text beside it says what it watches.*

## Install

Open Settings, System Configuration, MOS Hub Settings and add [mos-templates](https://github.com/luuvasara/mos-templates), the list of our plugins and app templates: `https://github.com/luuvasara/mos-templates`. Then install "Server Checkup" from the hub. Checking starts at once, every 10 minutes.

To build the package yourself: `./build.sh` (needs git and Docker) writes `dist/server-checkup-*.deb`. `./test.sh` runs the tests.

## What is checked

| Check | Alerts when | Left to MOS |
| --- | --- | --- |
| Disk health | the drive's own health test fails; an NVMe drive warns or counts media errors | temperature, rising SMART counts |
| ZFS pools | not ONLINE, read, write or checksum errors, damaged files, a pool that was there is gone | |
| Fill level | a ZFS pool outside MOS's pool list reaches 90% (changeable) | the fill level of MOS's own pools |
| Btrfs pools | device errors counted, a drive missing | |
| Mounted pools | a pool set to mount at start is not mounted | |
| Containers | one that should run (autostart or restart policy) stays stopped, or is unhealthy | |
| Cron jobs | a job ends with an error | |
| UPS monitoring | it is switched on and not running | a UPS that stops answering |
| Boot stick | less than a tenth free (at most 1 GB counts); names the folder that takes the most | |
| Memory | `/` or `/tmp` (both in memory) under a tenth free, or under a twentieth of the memory (at most 1 GB) usable for half an hour; the ZFS cache counts as free | |

Each check can be switched off, and one thing can be ignored from the page. A problem is told once, again if it gets worse, and then "well again". At most 8 messages per check run; the rest follow with the next one.

The page lists what was sent and how each stands: open, solved (after how long), ignored or closed. The list is kept on the flash drive (the last 200), because MOS's Notifications page does not mark a problem as solved and is empty after a restart unless "Persist Notifications" is on (MOS settings, System). Every message ends with "State: Server Checkup page."

A second small process watches the checks and alerts when none has run for twice the interval plus 3 minutes.

No check wakes a sleeping disk, and none changes, repairs or restarts anything.

On the page every finding has an icon that says its level on hover or tap, with a legend above the list.

## Settings that cause trouble later

Rules look at how the server is set up. They change nothing. Advice stays on the page; a warning is also sent. The check of installed plugins (next section) is a rule too, with its own switches.

| Rule | Level |
| --- | --- |
| No limit on ZFS memory with virtual machines defined | advice |
| Container logs without a size limit (a log over 1 GB: warning) | advice |
| SSH login for root by password with no key set up | advice |
| A web page user named admin or administrator | advice |
| No scheduled backup of the boot stick's settings | advice |
| A ZFS pool with no scrub for 90 days | advice |
| The web page's certificate ends within 30 days (ended: error) | warning |
| Virtual machines on autostart need more memory than there is | warning |
| A running virtual machine in which no guest agent answers, three checks in a row (sent once) | advice |
| A running virtual machine without a connection for a guest agent (only on the page) | advice |
| The clock is not synchronised | warning |
| A cron job names a program that is not there | warning |
| [Scrub and Self-Test](https://github.com/luuvasara/mos-scrub-self-test), if installed, has an open finding (it sends its own notification) | advice |

For a clock that is not synchronised the finding says why, as far as `ntpq -pn` tells: no time server answers; fewer
answer than the time service needs (`minsane` in `/etc/ntpsec/ntp.conf`); the servers disagree (`ntpq` marks them
`x`); or they answer and none has been chosen. It gives how far off they find the clock, and changes no time setting.
Nothing is said in the first 30 minutes after a start, nor while a server is chosen and the clock is less than a second off.

A rule is one file, `rule_<id>.go`: level, title, why, fix, link, source (needed for advice), the check, and its own
test cases with at least one that finds and one that does not. Add one by a pull request. Advice has to hold for any
server and name its source.

### The guest agent of a virtual machine

The [QEMU guest agent](https://wiki.libvirt.org/Qemu_guest_agent.html) is a small program inside a virtual machine that
answers the server. With it, a shutdown is asked of the system itself instead of by the power button, and a snapshot can
first have the files written out. It needs two things:

1. **A connection to the virtual machine.** On the VM page choose Edit VM, turn on Guest agent and save. Then shut the
   virtual machine down and start it; a restart from inside is not enough. Is there no such switch in your version of
   MOS, see [below](#without-the-switch).
2. **The agent in the virtual machine:**

| System | Install and start |
| --- | --- |
| [Debian](https://packages.debian.org/stable/qemu-guest-agent), [Ubuntu](https://packages.ubuntu.com/search?keywords=qemu-guest-agent&searchon=names) | `sudo apt install qemu-guest-agent`, then `sudo systemctl start qemu-guest-agent` |
| [Fedora](https://packages.fedoraproject.org/pkgs/qemu/qemu-guest-agent/), RHEL, Rocky, Alma | `sudo dnf install qemu-guest-agent`, then `sudo systemctl start qemu-guest-agent` |
| [Arch](https://archlinux.org/packages/extra/x86_64/qemu-guest-agent/) | `sudo pacman -S qemu-guest-agent`, then `sudo systemctl start qemu-guest-agent` |
| [openSUSE](https://doc.opensuse.org/documentation/leap/virtualization/html/book-virtualization/cha-qemu-ga.html) | `sudo zypper install qemu-guest-agent`, then `sudo systemctl start qemu-guest-agent` |
| Windows | Attach the [VirtIO ISO](https://github.com/virtio-win/virtio-win-pkg-scripts/blob/master/README.md): download it in MOS under Settings, VM service, then choose it in Edit VM under VirtIO drivers. In the Device Manager give "PCI Simple Communications Controller" the [driver](https://pve.proxmox.com/wiki/Windows_VirtIO_Drivers) from the folder `vioserial`, then run `guest-agent\qemu-ga-x86_64.msi` |

The finding goes away with the next check after the agent answers. Some systems have no agent; press Ignore there.
Longer guide with pictures for Windows: [Proxmox wiki](https://pve.proxmox.com/wiki/Qemu-guest-agent). What is checked
is whether something in the virtual machine holds the connection open; no command is sent to it. One that is off or
paused is not judged.

#### Without the switch

The connection is then added by hand: choose Edit XML on the VM page, put these lines before `</devices>` and save.

```xml
<channel type='unix'>
  <target type='virtio' name='org.qemu.guest_agent.0'/>
</channel>
```

After changing the virtual machine in its form, look whether the lines are still there.

## Installed plugins with a known problem

MOS has no way of its own to retire, block or version-limit a plugin: install and update checks go to the plugin's
own repository, so a plugin removed from the hub stays installed. Server Checkup compares what is installed with a
list and says which plugin, which version, why, where that is written and what to do. It removes, blocks and updates
nothing.

| State | Level | Message |
| --- | --- | --- |
| outdated | advice | one |
| vulnerable | warning | one |
| rogue | error | one |

Two lists are read, each with its own switch, both on by default. The addresses are fixed:

| List | Kept by | Address |
| --- | --- | --- |
| MOS Hub list | the keeper of the MOS Hub's list | `https://raw.githubusercontent.com/ich777/mos-templates/master/plugin-notices.json` |
| luuvasara list | the maker of this plugin | `https://raw.githubusercontent.com/luuvasara/mos-templates/main/plugin-notices.json` |

- Each is read once a day and on "Check now". It is an ordinary download: nothing about the server or its plugins is
  sent; GitHub sees the server's internet address. A list that could not be read is tried again after 6 hours; while
  none has been read since the server started, after 10 minutes, then less and less often.
- Where nothing is published yet, the page says so. That is not an error, and not "no problems" either.
- The lists are kept and judged apart. One that cannot be read, is older than the copy held or is not published any
  more leaves its copy in use, and the page says so; after 7 days of failed readings that is also sent.
- A plugin in both lists gives one finding and one message, at the more serious state, with both sources.
- Switching a list off removes its findings and its copy.

A list looks like this:

```json
{
  "schema": 1,
  "serial": 2,
  "updated": "2026-12-30",
  "entries": [
    {
      "id": "example-fault",
      "repository": "https://git.example.org/someone/some-plugin",
      "affected": { "upto": "2026.1201.1" },
      "state": "vulnerable",
      "date": "2026-12-30",
      "reason": "What happens, in one or two sentences.",
      "source": "https://git.example.org/someone/some-plugin/issues/1",
      "instead": "What to do.",
      "fixed": "2026.1202.1",
      "when": { "docker_network": "ipvlan" }
    }
  ]
}
```

- `serial` grows with every change; a list with a smaller one than the copy held is not taken. `repository` is the exact address of one repository; capitals, `.git` and a slash
  at the end do not matter, and there are no wildcards.
- `affected` is `{"all": true}`, or `from`, `upto` or both (included). `state` is `outdated`, `vulnerable` or `rogue`.
- `fixed` and `when` may be left out. `when` knows one condition: a Docker network of kind `ipvlan` or `macvlan` exists.
- An entry with anything else in it is not used, and the page says the list was not fully read.

## Limits

- A sleeping disk is checked the next time it is awake.
- Disks without SMART (many USB sticks, virtual disks) are not judged. A SATA, SAS or NVMe disk that does not answer the health question is reported as "Disk health could not be checked".
- A job that fails on some runs and not others is reported each time it starts failing again.
- Cron jobs are known from the cron log (`/var/log/cron`). Which jobs there are is read from `crontab -l`, `/etc/crontab` and `/etc/cron.d`. A job that hangs is not noticed.
- If the whole server, or its network, is down, nothing can be sent from it.
- `zpool status` on a suspended pool can hang; the check gives up after 30 seconds and says it could not check.

From a terminal: `mos-server-checkup check`, `status`, `test`.

## License

GPL-2.0, see [LICENSE](LICENSE).

# Changelog

## 2026.1230.1

- New check: warns when an installed plugin is on a list of those known to be outdated, vulnerable or rogue. Two lists are read once a day, one in the MOS Hub repository and one in ours, each with its own switch and both on; nothing about the server is sent. Nothing is removed, blocked or updated.
- The SSH advice links to SSH Access where that is installed.
- The pointer can move onto a tooltip and rest there.
- Fixed: an NVMe drive that is only warm is no longer reported as failing. A disk that cannot be opened, and a Btrfs pool with a missing drive whose error counts cannot be read, are now reported.
- Fixed: a backup schedule with no destination for the boot stick, a scrub paused for months and SSH keys kept in another file are judged rightly; virtual machines are counted with the memory they get at their next start; a cron job's link is followed without looking into a pool.
- Fixed: after a save whose schedule could not be set, "Discard changes" no longer brings back older values.

## 2026.1229.1

- First version: checks for disks, ZFS and Btrfs pools, mounted pools, containers, cron jobs, UPS monitoring, the boot stick and memory, rules for settings that cause trouble later and for open findings of Scrub and Self-Test, three levels, with alerts through MOS notifications.

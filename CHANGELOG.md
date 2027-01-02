# Changelog

## 2027.102.2

- A virtual machine without an answering guest agent is reported once and stays on the page. In 2027.102.1 it was missing from the page and its notification came again at every check.
- Two virtual machines whose names differ only in a space or another special character have a finding each. Before, they shared one, so the second could go unreported.

## 2027.102.1

- A running virtual machine in which no guest agent answers is reported once, with what to install and how for Linux and Windows. One without a connection for an agent is shown on the page only. Every package and the VirtIO ISO is linked.
- A failed job from `/etc/cron.d` or `/etc/crontab`, where plugins keep their jobs, is reported. Before, it was forgotten as soon as root's own crontab had a line.
- A SATA, SAS or NVMe disk that does not answer the health question is reported as "Disk health could not be checked", once, and "well again" when it answers.

## 2027.101.1

- When the plugin is installed over itself, the running guard is replaced by the one of the new version.
- Your settings stay when the plugin is installed over itself: the package no longer brings a settings file, the defaults are in the program.
- The package takes its homepage, author and support link from the hub entry.

## 2026.1231.2

- Words in tinted boxes are written in the text colour, so that they can be read in the light theme too (orange on light orange was 2.1:1). The tint and the icon keep the colour.
- The Plugins page shows a picture for the plugin instead of a one-colour symbol.

## 2026.1230.4

- The clock warning is quiet in the first 30 minutes after a start, and while a time server is chosen and the clock is less than a second off. Before, a normal start could send a warning and "Well again" ten minutes later.
- Fixed: a time service that set the clock and then lost its servers was called "just set" at every check; it now says that no server answers.

## 2026.1230.3

- A list "Messages" on the page: what was sent, when, and whether it is open, solved (after how long), ignored or closed. It is kept on the flash drive, at most 200, and survives restarts. State from 2026.1230.1 and .2 is taken over.
- Every message ends with "State: Server Checkup page."
- A check that works again says so as "Works again". A check that was switched off is no longer called well again. A problem of a check that a new version no longer has is closed with a message.
- "Could not be checked" names whole reasons and says how many more there are, instead of cutting a name off.

## 2026.1230.2

- Fixed: a plugin built into the MOS image, whose record has no repository, is no longer reported as one that could not be checked.
- The clock warning says why: no time server answers, fewer answer than the time service needs, they disagree, or none has been chosen, with how far off the clock is, and what helps.
- Fixed: after a save whose schedule could not be set, the page no longer says that the written settings are not saved.
- Every finding's icon says its level, with a legend above the list, and an ignored item is taken back by pressing anywhere on it.

## 2026.1230.1

- New check: warns when an installed plugin is on a list of those known to be outdated, vulnerable or rogue. Two lists are read once a day, one in the MOS Hub repository and one in ours, each with its own switch and both on; nothing about the server is sent. Nothing is removed, blocked or updated.
- The SSH advice links to SSH Access where that is installed.
- The pointer can move onto a tooltip and rest there.
- Fixed: an NVMe drive that is only warm is no longer reported as failing. A disk that cannot be opened, and a Btrfs pool with a missing drive whose error counts cannot be read, are now reported.
- Fixed: a backup schedule with no destination for the boot stick, a scrub paused for months and SSH keys kept in another file are judged rightly; virtual machines are counted with the memory they get at their next start; a cron job's link is followed without looking into a pool.
- Fixed: after a save whose schedule could not be set, "Discard changes" no longer brings back older values.

## 2026.1229.1

- First version: checks for disks, ZFS and Btrfs pools, mounted pools, containers, cron jobs, UPS monitoring, the boot stick and memory, rules for settings that cause trouble later and for open findings of Scrub and Self-Test, three levels, with alerts through MOS notifications.

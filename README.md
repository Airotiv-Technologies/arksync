# arksync

Keep the saves on a retro handheld's SD card (R36S / ArkOS) in sync with a
self-hosted [RomM](https://github.com/rommapp/romm) library, without manual
file copying.

## The problem

You play on an R36S handheld. Your ROM/save library lives on RomM, running
on a separate machine. Right now, keeping saves in sync between the two means
manually copying files around and hoping you remember which side is newer.

## The idea

A small desktop app: plug the handheld's SD card into a card reader on your
PC, hit Sync, and it:

- Finds the save files on the card
- Matches each one to the right game on your RomM server
- Compares local vs. server saves (using RomM's own sync API) and figures out
  what changed on each side
- Pulls down what changed on the server, pushes up what changed locally
- If a game was played on *both* sides since the last sync, it won't guess —
  it flags the conflict and lets you choose which save to keep, per game

## Install

Prebuilt binary (Linux or macOS), no Go or git needed:

```sh
curl -fsSL https://raw.githubusercontent.com/Airotiv-Technologies/arksync/main/get.sh | bash
```

Windows: download the latest `arksync_Win_*.zip` from the
[Releases page](https://github.com/Airotiv-Technologies/arksync/releases).

From source (any platform with Go installed):

```sh
curl -fsSL https://raw.githubusercontent.com/Airotiv-Technologies/arksync/main/bootstrap.sh | bash
```

## Usage

```sh
arksync config init     # point it at your RomM server
arksync sync --dry-run  # see what would change, without touching anything
arksync sync            # run the sync
arksync gui             # or just use the graphical interface
```

## Status

Released. Binaries for Linux, Windows and macOS are published on the
[Releases page](https://github.com/Airotiv-Technologies/arksync/releases)
for every tagged version.

## License

MIT — see [LICENSE](LICENSE).

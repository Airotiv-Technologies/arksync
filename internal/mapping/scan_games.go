package mapping

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"arksync/internal/model"
	"arksync/internal/pathsafe"
)

// nonROMSubdirNames are subfolder names, found anywhere under a platform
// folder, that hold save data or other non-ROM content rather than game
// files — the union of every dedicated save subfolder this package's save
// scanners already know about (nvram/hi/memcard/diff for arcade,
// backup/savestates/cheats/bg/slot2/optional for DraStic/NDS, ppsspp for
// PSP's standalone save tree), plus metadataDirNames (box art etc.).
// ScanGames skips descending into any of these entirely, the same way each
// save scanner above only ever looks inside its own one or two known
// subfolders.
var nonROMSubdirNames = map[string]bool{
	// Arcade (scan_arcade.go).
	"nvram":   true,
	"hi":      true,
	"memcard": true,
	"diff":    true,
	// DraStic/NDS (scan_drastic.go).
	"backup":     true,
	"savestates": true,
	"cheats":     true,
	"bg":         true,
	"slot2":      true,
	"optional":   true,
	// PPSSPP (scan_ppsspp.go).
	"ppsspp": true,
}

// nonROMExtensions are file extensions that are save data, not ROM content,
// when found anywhere under a platform folder — built from the very same
// extension sets this package's save scanners already recognize
// (retroArchSaveExtensions, arcadeSaveExtensions, draSticSaveExt), rather
// than a second hand-maintained copy that could silently drift from them.
// Checked in addition to nonROMSubdirNames because a few of these (RetroArch
// saves, and cps1/cps2/cps3/neogeo's arcade saves) sit directly next to the
// ROM at the platform-folder top level rather than in a dedicated subfolder.
var nonROMExtensions = buildNonROMExtensions()

func buildNonROMExtensions() map[string]bool {
	exts := map[string]bool{draSticSaveExt: true}
	for ext := range retroArchSaveExtensions {
		exts[ext] = true
	}
	for ext := range arcadeSaveExtensions {
		exts[ext] = true
	}
	return exts
}

// ScanGames scans root (an ArkOS platform folder, e.g. "<EASYROMS>/snes")
// for ROM files (SIN01.1): every regular file found, at any depth (curated
// sub-collection folders nest arbitrarily, per ARKOS-SD-CARD-NOTES.md), that
// isn't ES-DE/ArkOS metadata, a save-state file, a known save extension, or
// inside a known non-ROM subfolder (see nonROMSubdirNames/nonROMExtensions).
// This is deliberately the inverse of each save scanner in this package:
// since a platform's ROM files always sit flat in its own folder regardless
// of which save convention applies (ARKOS-SD-CARD-NOTES.md: "ROM files
// themselves stay flat"), "not a save/not metadata" is itself a reliable
// definition of "is a ROM" for this layout, rather than needing a per-format
// allowlist of ROM extensions (which would have to be kept in sync with
// every emulator core ArkOS ships).
//
// Errors reading an individual candidate file are collected and returned
// alongside whatever ROMs were successfully found, matching every other
// scanner in this package: one bad file must not hide every other ROM on
// the card.
func ScanGames(root, platformSlug string) ([]model.Game, []error) {
	var games []model.Game
	var errs []error

	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			errs = append(errs, fmt.Errorf("walking %s: %w", path, err))
			return nil // keep scanning siblings
		}
		if d.IsDir() {
			if path != root && (metadataDirNames[d.Name()] || nonROMSubdirNames[d.Name()]) {
				return filepath.SkipDir
			}
			return nil
		}

		name := d.Name()
		if metadataNames[name] {
			return nil
		}
		if isSaveStateFile(name) {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if nonROMExtensions[ext] {
			return nil
		}

		safePath, serr := pathsafe.Join(root, mustRel(root, path))
		if serr != nil {
			errs = append(errs, serr)
			return nil
		}

		st, serr := os.Stat(safePath)
		if serr != nil {
			errs = append(errs, fmt.Errorf("stat %s: %w", safePath, serr))
			return nil
		}
		if !st.Mode().IsRegular() {
			return nil
		}

		matchKey, _ := MatchKeyFromFilename(name)
		games = append(games, model.Game{
			Platform:  platformSlug,
			MatchKey:  matchKey,
			FileName:  name,
			Path:      safePath,
			SizeBytes: st.Size(),
		})
		return nil
	})
	if walkErr != nil {
		errs = append(errs, fmt.Errorf("walking %s: %w", root, walkErr))
	}
	return games, errs
}

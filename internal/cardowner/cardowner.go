// Package cardowner reads the optional "owner.md" file an EASYROMS card may
// carry at its root: a one-line RomM username naming which configured
// account this card belongs to, so plugging a different family member's
// card into the same machine picks their account automatically instead of
// always syncing to whatever account happens to be this machine's default.
package cardowner

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// fileName is owner.md's fixed name at an EASYROMS card's root.
const fileName = "owner.md"

// Username returns the RomM username named by cardPath's owner.md file: the
// first non-blank line, trimmed. A card with no owner.md returns ("", nil)
// — the feature is entirely opt-in per card, so a missing file is not an
// error. Any other read failure (e.g. permissions) is returned as an error.
func Username(cardPath string) (string, error) {
	f, err := os.Open(filepath.Join(cardPath, fileName))
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("cardowner: reading %s: %w", fileName, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if line := strings.TrimSpace(scanner.Text()); line != "" {
			return line, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("cardowner: reading %s: %w", fileName, err)
	}
	return "", nil
}

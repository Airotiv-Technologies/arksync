// Package assets embeds the artwork shared across packaging targets
// (Linux desktop icon, Windows .ico, macOS .icns, and the Fyne runtime
// window/taskbar/Dock icon) so there is a single canonical source image.
package assets

import _ "embed"

//go:embed icon.png
var IconPNG []byte

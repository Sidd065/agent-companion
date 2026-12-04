//go:build !linux

package desktop

import "github.com/godbus/dbus/v5"

// GNOME runs on Linux; what gnome.go needs of gnome_keymap_linux.go is here
// in name only, so that the package builds everywhere the daemon does.

type keyOverlay struct{}

func (s *gnomeSource) keycodeFor(sym uint32, down bool) int { return 0 }

func (s *gnomeSource) keymapChanged(current map[string]dbus.Variant) {}

func (s *gnomeSource) resetKeymap() {}

//go:build !linux

package desktop

// X11 sessions are looked for on Linux (x11_linux.go); elsewhere a desktop
// with an X server is shown through a VNC server of its own (desktopVnc).

func findX11(m *Manager) backend { return nil }

func resetX11Found() {}

//go:build !linux

package desktop

// wlroots sessions are Linux's: elsewhere there is nothing to type into.

type wlrootsTyper struct{}

func newWlrootsTyper(string, func(string, ...any)) *wlrootsTyper { return &wlrootsTyper{} }
func (w *wlrootsTyper) wants(uint32) bool                        { return false }
func (w *wlrootsTyper) typeKey(uint32, bool) bool                { return false }
func (w *wlrootsTyper) close()                                   {}

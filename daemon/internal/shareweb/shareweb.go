// Package shareweb holds the page that a share link opens in a browser.
//
// The page is a small web app of its own (desktop/packages/web, the "share"
// entry). scripts/build-share-page.sh builds it into the page folder here, and
// the daemon carries it inside its binary: a link then works wherever the
// daemon does, with no other server and no file to install beside it.
//
// A daemon built from a checkout where that script has not run has no page.
// It then does not offer share links at all (the "share.links" capability is
// left out), rather than hand out links that open nothing.
package shareweb

import (
	"embed"
	"io/fs"
	"os"
)

//go:embed all:page
var built embed.FS

// Index is the page's document.
const Index = "index.html"

// HostKeyMark stands in the document where the daemon's public key belongs.
// The daemon puts the key there each time it serves the page.
const HostKeyMark = "__AGENTC_HOST_KEY__"

// FS returns the page's files, or nil when this daemon has none.
//
// AGENTC_SHARE_PAGE_DIR names a folder to serve in place of the built-in
// page, for working on the page and for tests. When it is set, that folder is
// all there is: one without a page in it means a daemon without a page.
func FS() fs.FS {
	if dir := os.Getenv("AGENTC_SHARE_PAGE_DIR"); dir != "" {
		d := os.DirFS(dir)
		if _, err := fs.Stat(d, Index); err != nil {
			return nil
		}
		return d
	}
	sub, err := fs.Sub(built, "page")
	if err != nil {
		return nil
	}
	if _, err := fs.Stat(sub, Index); err != nil {
		return nil
	}
	return sub
}

// Available reports whether this daemon can serve the page.
func Available() bool { return FS() != nil }

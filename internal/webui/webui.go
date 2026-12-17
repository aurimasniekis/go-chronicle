// Package webui serves the web interface, which is built from web/ into dist.
package webui

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"strings"

	"github.com/aurimasniekis/go-x/spa"
)

//nolint:gochecknoinits // the type must be known before any file is served
func init() {
	// Go's table has no entry for web app manifests.
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

//go:embed all:dist
var dist embed.FS

// csp is go-x's nonce policy, with WebAssembly allowed to compile: the
// terminal view draws with ghostty-web. It allows no eval of JavaScript.
var csp = strings.Replace(spa.NonceCSP, "script-src 'self'", "script-src 'self' 'wasm-unsafe-eval'", 1)

// Handler serves the interface and answers unknown paths below the prefixes
// with 404 instead of the page.
func Handler(apiPrefixes ...string) (http.Handler, error) {
	return handler(spa.Sub(dist, "dist"), apiPrefixes...)
}

func handler(fsys fs.FS, apiPrefixes ...string) (http.Handler, error) {
	return spa.New(fsys,
		spa.WithAPIPrefix(apiPrefixes...),
		spa.WithHidden(".gitkeep"),
		spa.WithETag(),
		// Fixed names: browsers must ask again to find a new version.
		spa.WithRevalidate("sw.js", "manifest.webmanifest"),
		spa.WithNonce(nil, "csp-nonce"),
		spa.WithCSP(csp),
		spa.WithNotBuilt(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "The web interface is not part of this build. Run make web and build again.", http.StatusServiceUnavailable)
		})),
	)
}

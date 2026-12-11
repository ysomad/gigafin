// Package web embeds locales and static assets of the UI.
package web

//go:generate go tool esbuild js/main.js css/main.css --bundle --minify --outdir=static/dist --entry-names=app.min

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
)

// FS holds locales/*.json, static/* and dist/*, the data of the icon picker, which only
// the server reads. The sources of the bundle, web/js, web/css and web/icons, and the
// translations of web/locales/icons, which go generate turns into static/dist and dist,
// are not in it.
//
//go:embed locales/*.json static dist
var FS embed.FS

// Version is a hash of the static files. Pages add it to asset URLs as ?v= so browsers,
// which cache static files, load them anew once they change.
var Version = version()

func version() string {
	h := sha256.New()
	err := fs.WalkDir(FS, "static", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := FS.ReadFile(path)
		if err != nil {
			return err
		}
		h.Write([]byte(path))
		h.Write(b)
		return nil
	})
	if err != nil {
		panic("hash static files: " + err.Error())
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

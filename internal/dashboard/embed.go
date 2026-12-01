package dashboard

import (
	"embed"
	"io/fs"
)

// templateFS holds every embedded dashboard template. Guard tests walk it to
// make sure no template loads resources from an external origin.
//
//go:embed templates
var templateFS embed.FS

var dashboardHTML = mustReadTemplate(templateFS, "templates/dashboard.html")

func mustReadTemplate(fsys fs.FS, name string) []byte {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		panic("dashboard: embedded template missing: " + err.Error())
	}
	return b
}

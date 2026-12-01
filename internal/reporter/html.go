package reporter

import (
	"embed"
	"html/template"
	"io"

	"github.com/machiko/ramplio/v3/internal/metrics"
	"github.com/machiko/ramplio/v3/internal/webassets"
)

//go:embed templates/report.html
var templateFS embed.FS

// reportTmpl uses html/template so every report field (step names come from
// scenario files and HAR imports; `ramplio report` reads user-supplied JSON) is
// escaped for its context: HTML text, attributes, and JS string literals inside
// the report script.
//
// Chart.js is inlined through the chartJS func so the report draws charts fully
// offline. It returns template.JS, the one deliberate exception to escaping:
// the library is trusted, SHA-256-pinned code that must be emitted verbatim
// (webassets tests guarantee it contains no "</script" that would end the tag).
var reportTmpl = template.Must(
	template.New("report.html").
		Funcs(template.FuncMap{"chartJS": chartJS}).
		ParseFS(templateFS, "templates/report.html"),
)

func chartJS() template.JS {
	return template.JS(webassets.ChartJS)
}

// WriteHTML renders a Summary as a self-contained HTML report with no external
// origins: Chart.js is inlined and fonts fall back to system fonts.
func WriteHTML(w io.Writer, sum metrics.Summary) error {
	return WriteHTMLFromReport(w, SummaryToReport(sum))
}

// WriteHTMLFromReport renders a pre-built Report as HTML (used by the report command).
func WriteHTMLFromReport(w io.Writer, r Report) error {
	return reportTmpl.Execute(w, r)
}

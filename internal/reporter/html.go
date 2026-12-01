package reporter

import (
	"embed"
	"io"
	"text/template"

	"github.com/machiko/ramplio/v3/internal/metrics"
	"github.com/machiko/ramplio/v3/internal/webassets"
)

//go:embed templates/report.html
var templateFS embed.FS

// reportTmpl inlines Chart.js through the chartJS func so the report opens and
// draws charts fully offline. text/template is used on purpose: the library is
// trusted, pinned code that must be emitted verbatim (webassets tests guarantee
// it contains no "</script" that would end the tag early).
var reportTmpl = template.Must(
	template.New("report.html").
		Funcs(template.FuncMap{"chartJS": func() string { return webassets.ChartJS }}).
		ParseFS(templateFS, "templates/report.html"),
)

// WriteHTML renders a Summary as a self-contained HTML report with no external
// origins: Chart.js is inlined and fonts fall back to system fonts.
func WriteHTML(w io.Writer, sum metrics.Summary) error {
	return WriteHTMLFromReport(w, SummaryToReport(sum))
}

// WriteHTMLFromReport renders a pre-built Report as HTML (used by the report command).
func WriteHTMLFromReport(w io.Writer, r Report) error {
	return reportTmpl.Execute(w, r)
}

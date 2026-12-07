package lsp

import "github.com/gw31415/goda-filer.vim/plugins"

// Reporter listens on addr (as Listen) and returns the Reporter that sends
// the problems of each filer buffer as diagnostics: list it in
// godafiler.Options.Reporters. It is also a plugins.LabelsUser, so its
// server completes and describes the labels. The server lives as long as
// the process.
func Reporter(addr string) (plugins.Reporter, error) {
	l, err := Listen(addr)
	if err != nil {
		return nil, err
	}
	s := New("goda-filer")
	go s.Serve(l)
	return reporter{s}, nil
}

type reporter struct{ s *Server }

// UseLabels: plugins.LabelsUser (the server completes the labels).
func (r reporter) UseLabels(l plugins.Labels) { r.s.UseLabels(l) }

// Report sends the problems of each buffer to the document of its name
// (URIFromName: the URI the client makes of it).
func (r reporter) Report(bufs []plugins.BufferProblems) {
	for _, b := range bufs {
		ds := make([]Diagnostic, 0, len(b.Problems))
		for _, p := range b.Problems {
			d := Diagnostic{
				Range:    rangeOf(p.Line, p.Col, p.EndCol),
				Severity: p.Severity,
				Code:     p.Code,
				Source:   "goda-filer",
				Message:  p.Message,
			}
			for _, rel := range p.Related {
				d.RelatedInformation = append(d.RelatedInformation, RelatedInformation{
					Location: Location{URI: URIFromName(rel.Name), Range: rangeOf(rel.Line, rel.Col, rel.EndCol)},
					Message:  rel.Message,
				})
			}
			ds = append(ds, d)
		}
		r.s.Publish(URIFromName(b.Name), ds)
	}
}

func rangeOf(line, col, end int) Range {
	return Range{Start: Position{Line: line, Character: col}, End: Position{Line: line, Character: end}}
}

package gitlog

import (
	"testing"
	"time"
)

func TestLabelSpans(t *testing.T) {
	for subject, want := range map[string]string{
		"nvim: fix it":     "nvim:",
		"feat(ui)!: add":   "feat(ui)!:",
		`Revert "nvim: x"`: "Revert",
		"goda-filer の修正":   "",
		"Fix: the thing":   "Fix:",
	} {
		c := &commit{subject: subject, date: time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)}
		label := c.label()
		spans := labelSpans(c)
		if got := label[spans[0].Col:spans[0].End]; got != "2026-12-07" {
			t.Errorf("%q: date %q", subject, got)
		}
		got := ""
		if len(spans) > 1 {
			got = label[spans[1].Col:spans[1].End]
		}
		if got != want {
			t.Errorf("%q: scope %q, want %q", subject, got, want)
		}
	}
}

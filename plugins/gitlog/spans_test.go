package gitlog

import "testing"

func TestLabelSpans(t *testing.T) {
	for subject, want := range map[string]string{
		"nvim: fix it":     "nvim:",
		"feat(ui)!: add":   "feat(ui)!:",
		`Revert "nvim: x"`: "Revert",
		"goda-filer の修正":   "",
		"Fix: the thing":   "Fix:",
	} {
		c := &commit{subject: subject, message: subject + "\n\nthe body\n"}
		spans := labelSpans(c)
		got := ""
		if len(spans) > 0 {
			got = subject[spans[0].Col:spans[0].End]
		}
		if got != want {
			t.Errorf("%q: scope %q, want %q", subject, got, want)
		}
	}
}

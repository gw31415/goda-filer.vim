package gitstatus

import (
	"context"

	"github.com/gw31415/goda-filer.vim/backend"
)

// The Backend is a backend.Guide: the letters a file can be given, and
// what letters say (for an editor's completion and hover).

// Choices are the letters that stage, unstage or discard p (those Check
// takes), and the letters it has.
func (b *Backend) Choices(ctx context.Context, p string) ([]backend.Choice, error) {
	it, err := b.item(ctx, p)
	if err != nil {
		return nil, nil // a directory: nothing to choose
	}
	old := it.label()
	ox, oy := it.x, it.y
	var cs []backend.Choice
	add := func(label, action string) {
		for _, c := range cs {
			if c.Label == label {
				return
			}
		}
		if _, err := letters(it, old, label); err == nil {
			cs = append(cs, backend.Choice{Label: label, Action: action})
		}
	}
	switch {
	case it.conflict():
		add("M.", "mark resolved (fix the file first)")
	case it.untracked():
		add("A.", "stage")
	default:
		// Staging: the index letter is the one of the change.
		if ox == '.' {
			add(string([]byte{oy, '.'}), "stage")
		} else if oy != '.' {
			add(string([]byte{ox, '.'}), "stage the rest too")
		}
		// Unstaging: the change goes back to the work tree.
		if letter(ox) {
			switch {
			case ox == 'A' && oy != 'D':
				add("??", "unstage (untracked again)")
			case ox == 'R' || ox == 'C':
				add("..", "unstage")
			case oy == '.':
				add(string([]byte{'.', ox}), "unstage")
			default:
				add(string([]byte{'.', oy}), "unstage")
			}
		}
		// Discarding the work tree.
		if oy != '.' {
			if ox == '.' {
				add("..", "discard the change of the work tree (cannot be undone)")
			} else {
				add("..", "unstage and discard the change (cannot be undone)")
			}
		}
	}
	if len(cs) > 0 {
		cs = append(cs, backend.Choice{Label: old, Action: "leave as it is"})
	}
	return cs, nil
}

var conflicts = map[string]string{
	"DD": "conflict: deleted by both",
	"AU": "conflict: added by us",
	"UD": "conflict: deleted by them",
	"UA": "conflict: added by them",
	"DU": "conflict: deleted by us",
	"AA": "conflict: added by both",
	"UU": "conflict: modified by both",
}

var words = map[byte]string{
	'.': "unmodified",
	'M': "modified",
	'T': "type changed",
	'A': "added",
	'D': "deleted",
	'R': "renamed",
	'C': "copied",
}

// Describe says what the letters of the line of p say (git status
// --short, . for none).
func (b *Backend) Describe(ctx context.Context, p, label string) (string, error) {
	if m := meaning(label); m != "" {
		return "`" + label + "` " + m, nil
	}
	return "", nil
}

func meaning(label string) string {
	if len(label) != 2 {
		return ""
	}
	if m, ok := conflicts[label]; ok {
		return m
	}
	switch label {
	case "??":
		return "untracked"
	case "!!":
		return "ignored"
	}
	x, okx := words[label[0]]
	y, oky := words[label[1]]
	if !okx || !oky || label[1] == 'R' || label[1] == 'C' {
		return ""
	}
	return "index: " + x + ", work tree: " + y
}

package gitstatus

import (
	"context"

	"github.com/gw31415/goda-filer.vim/backend"
)

// The Backend is a backend.LabelGuide: the letters a file can be given, and
// what letters say (for an editor's completion and hover).

// LabelChoices are the letters that stage, unstage or discard p (those
// CheckRelabel takes), and the letters it has, as read.
func (b *Backend) LabelChoices(p, old string) []backend.LabelChoice {
	it, err := b.item(context.Background(), p)
	if err != nil || it.label() != old {
		return nil
	}
	ox, oy := it.x, it.y
	var cs []backend.LabelChoice
	add := func(label, action string) {
		for _, c := range cs {
			if c.Label == label {
				return
			}
		}
		if _, err := letters(it, old, label); err == nil {
			cs = append(cs, backend.LabelChoice{Label: label, Action: action})
		}
	}
	switch {
	case it.conflict():
		add("M.", "解決済みにする (先にファイルで直す)")
	case it.untracked():
		add("A.", "ステージする")
	default:
		// Staging: the index letter is the one of the change.
		if ox == '.' {
			add(string([]byte{oy, '.'}), "ステージする")
		} else if oy != '.' {
			add(string([]byte{ox, '.'}), "残りもステージする")
		}
		// Unstaging: the change goes back to the work tree.
		if letter(ox) {
			switch {
			case ox == 'A' && oy != 'D':
				add("??", "ステージを外す (未追跡に戻る)")
			case ox == 'R' || ox == 'C':
				add("..", "ステージを外す")
			case oy == '.':
				add(string([]byte{'.', ox}), "ステージを外す")
			default:
				add(string([]byte{'.', oy}), "ステージを外す")
			}
		}
		// Discarding the work tree.
		if oy != '.' {
			if ox == '.' {
				add("..", "作業ツリーの変更を捨てる (取り消せない)")
			} else {
				add("..", "ステージを外して変更を捨てる (取り消せない)")
			}
		}
	}
	if len(cs) > 0 {
		cs = append(cs, backend.LabelChoice{Label: old, Action: "今のまま"})
	}
	return cs
}

var conflicts = map[string]string{
	"DD": "衝突: 両方で削除",
	"AU": "衝突: こちらで追加",
	"UD": "衝突: あちらで削除",
	"UA": "衝突: あちらで追加",
	"DU": "衝突: こちらで削除",
	"AA": "衝突: 両方で追加",
	"UU": "衝突: 両方で変更",
}

var words = map[byte]string{
	'.': "なし",
	'M': "変更",
	'T': "種類の変更",
	'A': "追加",
	'D': "削除",
	'R': "名前の変更",
	'C': "コピー",
}

// LabelMeaning says what the letters say (git status --short, . for none).
func (b *Backend) LabelMeaning(p, label string) string {
	if len(label) != 2 {
		return ""
	}
	if m, ok := conflicts[label]; ok {
		return m
	}
	switch label {
	case "??":
		return "未追跡"
	case "!!":
		return "無視"
	}
	x, okx := words[label[0]]
	y, oky := words[label[1]]
	if !okx || !oky || label[1] == 'R' || label[1] == 'C' {
		return ""
	}
	return "ステージ済み: " + x + "、作業ツリー: " + y
}

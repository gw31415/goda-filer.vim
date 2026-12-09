package gitlog

// Editing the log rewrites the history of HEAD (the log is a
// backend.Editor). What a saved buffer of the log means:
//
//	a commit line in another place among the commits   the new order
//	the message changed (the line: its first line)     reword
//	a commit line right under another commit line      fixup: put into it
//	a file (or a directory) line under another commit  its change moves there
//	a commit line deleted                              drop the commit
//	a file (or a directory) line deleted               drop its change
//
// The path of a change does not change: a file line goes under another
// commit at the same path (a new directory line may be typed to hold it).
// The rest is refused before it is saved: a line copied or added (but a
// directory), a file at the top, a commit that would have no change left,
// an empty message, a merge in the commits to rewrite, a commit already
// pushed (in a remote-tracking branch) when Domains.Pushed is
// PushedRefuse, a rebase or a merge going on. Otherwise a rewrite of
// pushed commits is asked with a warning, whatever the setting; the setting
// says whether the diagnostics warn while the log is edited (the quick
// Check).
//
// The new commits are made in memory (git merge-tree), from the oldest
// changed one up, before anything is asked: a conflict refuses the save and
// names the commit and the files, and nothing changes. Saving then moves
// HEAD (its branch) to the new commits, and sets ORIG_HEAD to the old one
// (git reset --keep ORIG_HEAD undoes it). The work tree is left as it is
// when the new HEAD has the same tree as the old one (a new order, a
// reword, a fixup, a change moved: the same changes in the end); when it
// has not (something dropped), git reset --keep updates it, and refuses if
// a file it changes has changes of its own. The changes staged stay
// staged: the index is put over the new HEAD (git merge-tree), and a
// staged change that does not apply there refuses the save.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gw31415/goda-filer.vim/backend"
)

// newCommit is a commit of the new history: the commit it keeps the
// message and the author of (own), and the changes it takes, by the commit
// they are of.
type newCommit struct {
	own  *commit
	line int
	// message: the new message, when it is not that of own ("" otherwise).
	message string
	fixups  []*commit
	items   map[*commit][]string // origin -> paths of its changes (sorted)
}

// rewrite is what an arrangement of the log does.
type rewrite struct {
	steps    []backend.Change
	problems []backend.Problem
	old      []*commit // oldest first
	news     []*newCommit
	from     int    // the index in old (and news) of the first commit made anew
	base     string // the parent of old[from] ("" for none)
	oldHead  string
}

func (rw *rewrite) refuse(line int, format string, args ...any) {
	rw.problems = append(rw.problems, backend.Problem{Item: line, Msg: fmt.Sprintf(format, args...)})
}

func (rw *rewrite) warn(line int, format string, args ...any) {
	rw.problems = append(rw.problems, backend.Problem{Item: line, Msg: fmt.Sprintf(format, args...), Warning: true})
}

// refused: a problem refuses it (not only warnings).
func (rw *rewrite) refused() bool {
	return slices.ContainsFunc(rw.problems, func(p backend.Problem) bool { return !p.Warning })
}

func (rw *rewrite) step(line int, format string, args ...any) {
	// Undone with git reset --keep ORIG_HEAD.
	rw.steps = append(rw.steps, backend.Change{Item: line, What: fmt.Sprintf(format, args...), Undoable: true})
}

// analyze reads an edit of the lines of the log against h.
func (b *Log) analyze(ctx context.Context, h *history, a backend.Edit) *rewrite {
	rw := &rewrite{}
	if a.Root != "" {
		rw.refuse(-1, "the history is edited from the top of the log, not from a commit")
		return rw
	}
	lines := a.Items
	gone := map[string]bool{}
	for _, p := range a.Gone {
		gone[p] = true
	}
	at := map[string]int{} // path as read -> line
	for i, l := range lines {
		if _, dup := at[l.Path]; dup && l.Path != "" {
			rw.refuse(i, "lines cannot be copied here: delete this one")
		} else if l.Path != "" {
			at[l.Path] = i
		}
	}
	if len(rw.problems) > 0 {
		return rw
	}
	// top is the commit line a line is under (itself for one at the top).
	top := func(i int) int {
		for lines[i].Parent >= 0 {
			i = lines[i].Parent
		}
		return i
	}
	isCommit := func(p string) bool { return p != "" && !strings.Contains(p, "/") }

	fate := map[*commit]*newCommit{} // a commit kept, or fixed up into another
	var order []*newCommit           // newest first
	var fixupLines []int
	for i, l := range lines {
		switch {
		case l.Parent < 0 && l.Path == "":
			rw.refuse(i, "a commit cannot be made here: only lines of the log go at the top")
		case l.Parent < 0 && !isCommit(l.Path):
			rw.refuse(i, "a file goes under a commit")
		case l.Parent < 0:
			c := h.byName[l.Path]
			if c == nil {
				rw.refuse(i, "%s is not in the log any more: reload it", l.Path)
				continue
			}
			nc := &newCommit{own: c, line: i, items: map[*commit][]string{}}
			switch {
			case strings.TrimSpace(backend.FirstLine(l.Label)) == "":
				rw.refuse(i, "the subject is empty")
			case l.Label != c.message:
				nc.message = l.Label
			}
			fate[c] = nc
			order = append(order, nc)
		case isCommit(l.Path):
			if lines[l.Parent].Parent >= 0 || !isCommit(lines[l.Parent].Path) {
				rw.refuse(i, "a commit goes at the top, or right under another commit (fixup)")
				continue
			}
			fixupLines = append(fixupLines, i)
		}
	}
	for _, i := range fixupLines {
		l := lines[i]
		c, into := h.byName[l.Path], fate[h.byName[lines[l.Parent].Path]]
		if c == nil || into == nil {
			continue
		}
		if l.Label != c.message {
			rw.refuse(i, "the message of a commit fixed up is dropped: do not edit it")
			continue
		}
		into.fixups = append(into.fixups, c)
		fate[c] = into
	}

	// The lines of files and directories: under a commit, at their path.
	rel := func(i int) string {
		// The path after the commit line at the top, and after a commit
		// line fixed up into it.
		p := lines[i].At
		_, p, _ = strings.Cut(p, "/")
		if q := lines[i].Parent; q >= 0 {
			for ; lines[q].Parent >= 0; q = lines[q].Parent {
				if isCommit(lines[q].Path) {
					_, p, _ = strings.Cut(p, "/")
					break
				}
			}
		}
		return p
	}
	for i, l := range lines {
		if l.Parent < 0 || isCommit(l.Path) {
			continue
		}
		if l.Path == "" {
			if !l.Dir {
				rw.refuse(i, "a file cannot be added to a commit here: only a directory line, to hold the lines moved into it")
			} else if !slices.ContainsFunc(lines, func(o backend.Item) bool { return o.Parent == i }) {
				rw.refuse(i, "an empty directory: put the lines of the changes to move in it, or delete it")
			}
			continue
		}
		_, orig, _ := strings.Cut(l.Path, "/")
		if got := rel(i); got != orig {
			rw.refuse(i, "the path of a change cannot be changed: put it at %s in the commit", orig)
		}
		if l.Label != "" {
			rw.refuse(i, "the line of a change cannot be edited")
		}
	}
	if len(rw.problems) > 0 {
		return rw
	}

	// Where each change of a commit goes: with its own line, else with
	// the nearest line above it (its directory, its commit), unless a line
	// between is gone.
	dest := func(p string) (*newCommit, bool) {
		for q := p; ; q = backend.Parent(q) {
			if i, ok := at[q]; ok {
				c := h.byName[lines[top(i)].Path]
				return fate[c], true
			}
			if gone[q] {
				return nil, false
			}
			if !strings.Contains(q, "/") {
				return nil, false // a commit on no line: not shown, left
			}
		}
	}
	touched := map[*commit]bool{}
	for _, l := range lines {
		if l.Path != "" && strings.Contains(l.Path, "/") {
			touched[h.byName[strings.SplitN(l.Path, "/", 2)[0]]] = true
		}
	}
	for _, p := range a.Gone {
		touched[h.byName[strings.SplitN(p, "/", 2)[0]]] = true
	}
	for c, nc := range fate {
		if nc.own != c {
			touched[c] = true
		}
	}
	delete(touched, nil)
	// whole: the commits whose every change goes with them (not read).
	whole := map[*commit]bool{}
	var dropped []string
	for _, c := range h.commits {
		_, shown := at[c.short]
		if !touched[c] {
			if nc := fate[c]; nc != nil {
				whole[c] = true
				nc.items[c] = nil
			} else if !shown && !gone[c.short] {
				rw.refuse(-1, "%s is not shown: reload the log", c.short)
			}
			continue
		}
		t, err := b.r.diff(ctx, c)
		if err != nil {
			rw.refuse(-1, "%s: %v", c.short, err)
			continue
		}
		paths := make([]string, 0, len(t.files))
		for p := range t.files {
			paths = append(paths, p)
		}
		slices.Sort(paths)
		all := fate[c] != nil
		for _, p := range paths {
			nc, ok := dest(c.short + "/" + p)
			if !ok {
				all = false
				if fate[c] != nil {
					dropped = append(dropped, fmt.Sprintf("drop %s of %s", p, c.short))
				}
				continue
			}
			nc.items[c] = append(nc.items[c], p)
			if nc != fate[c] {
				all = false
				rw.step(nc.line, "move %s from %s to %s", p, c.short, nc.own.short)
			}
		}
		if all {
			whole[c] = true
			fate[c].items[c] = nil
		}
	}
	for _, d := range dropped {
		rw.step(-1, "%s", d)
	}

	// The old history and the new, oldest first.
	rw.old = slices.Clone(h.commits)
	slices.Reverse(rw.old)
	rw.news = slices.Clone(order)
	slices.Reverse(rw.news)
	for _, c := range rw.old {
		if fate[c] == nil {
			rw.step(-1, "drop %s %s", c.short, c.subject)
		}
	}
	unchanged := func(nc *newCommit) bool {
		return len(nc.fixups) == 0 && len(nc.items) == 1 && whole[nc.own] && nc.items[nc.own] == nil && nc.message == ""
	}
	for rw.from < len(rw.old) && rw.from < len(rw.news) && rw.news[rw.from].own == rw.old[rw.from] && unchanged(rw.news[rw.from]) {
		rw.from++
	}
	if rw.from == len(rw.old) && rw.from == len(rw.news) {
		rw.steps = nil
		return rw // nothing changes
	}
	for _, nc := range rw.news[rw.from:] {
		if len(nc.items) == 0 {
			rw.refuse(nc.line, "%s would have no change left: delete its line to drop it, or put it under another commit (fixup)", nc.own.short)
		}
		if nc.message != "" {
			if was, now := backend.FirstLine(nc.own.message), backend.FirstLine(nc.message); was != now {
				rw.step(nc.line, "reword %s: %s → %s", nc.own.short, was, now)
			} else {
				rw.step(nc.line, "reword %s: the message after the subject", nc.own.short)
			}
		}
		for _, f := range nc.fixups {
			rw.step(nc.line, "fixup %s %s into %s", f.short, f.subject, nc.own.short)
		}
	}
	// The commits kept, in the old order and in the new.
	var was, now []*commit
	for _, c := range rw.old {
		if nc := fate[c]; nc != nil && nc.own == c {
			was = append(was, c)
		}
	}
	for _, nc := range rw.news {
		now = append(now, nc.own)
	}
	if !slices.Equal(was, now) {
		rw.step(-1, "put the commits in the new order")
	}

	// What is rewritten must be a line of single-parent commits.
	if rw.from > 0 {
		rw.base = rw.old[rw.from-1].hash
	} else {
		rw.base = rw.old[0].parent
	}
	for i := rw.from; i < len(rw.old); i++ {
		c := rw.old[i]
		want := rw.base
		if i > rw.from {
			want = rw.old[i-1].hash
		}
		if c.parents > 1 {
			rw.refuse(-1, "%s is a merge: a history with merges is not rewritten here", c.short)
			return rw
		}
		if c.parent != want {
			rw.refuse(-1, "%s is not on one line with the commits after it (a merge?): it is not rewritten here", c.short)
			return rw
		}
	}
	if len(rw.old) > 0 {
		rw.oldHead = rw.old[len(rw.old)-1].hash
	}
	return rw
}

// rewriteOf reads the log afresh and analyzes a against it, and checks
// that the repository can be rewritten: a rewrite of commits pushed
// already is refused (PushedRefuse) or warned of, whatever the setting.
func (b *Log) rewriteOf(ctx context.Context, a backend.Edit) (*rewrite, error) {
	b.r.forget()
	h, err := b.r.history(ctx, b.d.max())
	if err != nil {
		return nil, err
	}
	rw := b.analyze(ctx, h, a)
	if rw.refused() || len(rw.steps) == 0 {
		return rw, nil
	}
	if len(rw.news) == 0 {
		rw.refuse(-1, "every commit would be dropped")
		return rw, nil
	}
	for _, g := range []struct{ path, what string }{
		{"rebase-merge", "rebase"}, {"rebase-apply", "rebase"}, {"MERGE_HEAD", "merge"},
		{"CHERRY_PICK_HEAD", "cherry-pick"}, {"REVERT_HEAD", "revert"}, {"BISECT_LOG", "bisect"},
	} {
		out, err := b.r.git(ctx, "rev-parse", "--git-path", g.path)
		if err != nil {
			return nil, err
		}
		gp := strings.TrimSpace(string(out))
		if !filepath.IsAbs(gp) {
			gp = filepath.Join(b.r.top, gp)
		}
		if _, err := os.Stat(gp); err == nil {
			rw.refuse(-1, "a %s is going on: finish it first", g.what)
			return rw, nil
		}
	}
	as := PushedWarn // whatever the setting, but PushedRefuse
	if b.d.Pushed == PushedRefuse {
		as = PushedRefuse
	}
	if err := b.checkPushed(ctx, rw, as); err != nil {
		return nil, err
	}
	return rw, nil
}

// checkPushed: a rewrite of commits pushed already is refused
// (PushedRefuse) or warned of (else, but with PushedAllow when as is
// PushedAllow).
func (b *Log) checkPushed(ctx context.Context, rw *rewrite, as Pushed) error {
	if as == PushedAllow || rw.from >= len(rw.old) {
		return nil
	}
	ref, err := b.pushed(ctx, rw)
	if err != nil || ref == "" {
		return err
	}
	first := rw.old[rw.from]
	if as == PushedRefuse {
		rw.refuse(rw.lineOf(first), "%s is pushed already (in %s): pushed commits are not rewritten", first.short, ref)
	} else {
		rw.warn(rw.lineOf(first), "%s is pushed already (in %s): the new history needs a force push", first.short, ref)
	}
	return nil
}

// pushed is a remote-tracking branch that has the first commit rw makes
// anew ("" for none).
func (b *Log) pushed(ctx context.Context, rw *rewrite) (string, error) {
	out, err := b.r.git(ctx, "for-each-ref", "--contains", rw.old[rw.from].hash, "--format=%(refname:short)", "refs/remotes")
	if err != nil {
		return "", err
	}
	if refs := strings.Fields(string(out)); len(refs) > 0 {
		return refs[0], nil
	}
	return "", nil
}

// lineOf is the line of the new commit that c is in (-1 for none).
func (rw *rewrite) lineOf(c *commit) int {
	for _, nc := range rw.news {
		if nc.own == c || slices.Contains(nc.fixups, c) {
			return nc.line
		}
		if _, ok := nc.items[c]; ok {
			return nc.line
		}
	}
	return -1
}

// Check: what saving the lines of the log does to the history
// (backend.Editor). Quick: the lines read against the log, and whether the
// commits to rewrite are pushed already, as Domains.Pushed says (refused,
// warned of, or not). Else the new commits are made (in memory) to find the
// conflicts, and a rewrite of pushed commits is always warned of.
func (b *Log) Check(ctx context.Context, e backend.Edit, quick bool) ([]backend.Change, []backend.Problem) {
	if quick {
		h, err := b.r.history(ctx, b.d.max())
		if err != nil {
			return nil, []backend.Problem{{Item: -1, Msg: err.Error()}}
		}
		rw := b.analyze(ctx, h, e)
		if !rw.refused() && len(rw.steps) > 0 {
			b.checkPushed(ctx, rw, b.d.Pushed)
		}
		return nil, rw.problems
	}
	rw, err := b.rewriteOf(ctx, e)
	if err != nil {
		return nil, []backend.Problem{{Item: -1, Msg: err.Error()}}
	}
	if rw.refused() || len(rw.steps) == 0 {
		return nil, rw.problems
	}
	head, err := b.build(ctx, rw)
	if err != nil {
		return nil, rw.problems
	}
	same, err := b.sameTree(ctx, head, rw.oldHead)
	if err != nil {
		return nil, []backend.Problem{{Item: -1, Msg: err.Error()}}
	}
	n := len(rw.news) - rw.from
	what := fmt.Sprintf("rewrite %d commit(s)", n)
	if same {
		what += "; the work tree stays as it is"
	} else {
		what += "; the files of the work tree change (git reset --keep)"
		idx, conflicts, err := b.stagedOver(ctx, head, rw.oldHead)
		switch {
		case err != nil:
			return nil, []backend.Problem{{Item: -1, Msg: err.Error()}}
		case len(conflicts) > 0:
			rw.refuse(-1, "the changes staged in %s do not apply over the new history: commit or unstage them first", strings.Join(conflicts, ", "))
			return nil, rw.problems
		case idx != "":
			what += "; the staged changes stay staged"
		}
	}
	rw.step(-1, "%s (undo: git reset --keep ORIG_HEAD)", what)
	return rw.steps, rw.problems
}

// Apply rewrites the history as the lines say.
func (b *Log) Apply(ctx context.Context, e backend.Edit) error {
	defer b.r.forget()
	rw, err := b.rewriteOf(ctx, e)
	if err != nil {
		return err
	}
	for _, p := range rw.problems {
		if !p.Warning {
			return fmt.Errorf("%s", p.Msg)
		}
	}
	if len(rw.steps) == 0 {
		return nil
	}
	head, err := b.build(ctx, rw)
	if err != nil {
		return err
	}
	same, err := b.sameTree(ctx, head, rw.oldHead)
	if err != nil {
		return err
	}
	now, err := b.r.git(ctx, "rev-parse", "--verify", "HEAD")
	if err != nil || strings.TrimSpace(string(now)) != rw.oldHead {
		return fmt.Errorf("HEAD moved since the log was read: reload it")
	}
	if same {
		if _, err := b.r.git(ctx, "update-ref", "-m", "goda-filer: rewrite the history", "HEAD", head, rw.oldHead); err != nil {
			return err
		}
		_, err := b.r.git(ctx, "update-ref", "ORIG_HEAD", rw.oldHead)
		return err
	}
	idx, conflicts, err := b.stagedOver(ctx, head, rw.oldHead)
	if err != nil {
		return err
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("the changes staged in %s do not apply over the new history: commit or unstage them first", strings.Join(conflicts, ", "))
	}
	// git reset --keep writes the files (and ORIG_HEAD), and git read-tree
	// the index: they need the lock of the index.
	cmd := exec.CommandContext(ctx, "git", "-C", b.r.top, "reset", "-q", "--keep", head)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git reset --keep: %s", strings.TrimSpace(string(out)))
	}
	if idx == "" {
		return nil
	}
	cmd = exec.CommandContext(ctx, "git", "-C", b.r.top, "read-tree", idx)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git read-tree (the staged changes): %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// stagedOver is the index with the changes staged over oldHead put over
// the new HEAD head (the tree to read in the index after git reset --keep,
// which leaves the index as head has it): "" when nothing is staged.
// conflicts are the files whose staged changes do not apply over head.
func (b *Log) stagedOver(ctx context.Context, head, oldHead string) (tree string, conflicts []string, err error) {
	idx, err := b.r.gitIn(ctx, "", nil, "write-tree")
	if err != nil {
		return "", nil, err
	}
	old, err := b.r.gitIn(ctx, "", nil, "rev-parse", oldHead+"^{tree}")
	if err != nil || idx == old {
		return "", nil, err
	}
	// merge-tree takes commits: one of the index over oldHead.
	who := []string{"GIT_AUTHOR_NAME=goda-filer", "GIT_AUTHOR_EMAIL=goda-filer", "GIT_COMMITTER_NAME=goda-filer", "GIT_COMMITTER_EMAIL=goda-filer"}
	c, err := b.r.gitIn(ctx, "", who, "commit-tree", idx, "-p", oldHead, "-m", "the index")
	if err != nil {
		return "", nil, err
	}
	cmd := exec.CommandContext(ctx, "git", "-C", b.r.top, "merge-tree", "--write-tree", "--name-only", "--no-messages",
		"--merge-base="+oldHead, head, c)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	f := strings.Split(strings.TrimSpace(string(out)), "\n")
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 && len(f) > 0 {
			return "", f[1:], nil
		}
		return "", nil, fmt.Errorf("git merge-tree: %v", err)
	}
	return f[0], nil, nil
}

func (b *Log) sameTree(ctx context.Context, x, y string) (bool, error) {
	out, err := b.r.git(ctx, "rev-parse", x+"^{tree}", y+"^{tree}")
	if err != nil {
		return false, err
	}
	f := strings.Fields(string(out))
	return len(f) == 2 && f[0] == f[1], nil
}

// forget drops what was read of the log (a rewrite changes it).
func (r *repo) forget() {
	r.mu.Lock()
	r.hist = map[int]*history{}
	r.mu.Unlock()
}

// build makes the new commits, from rw.base up, and gives the new HEAD. A
// conflict is a problem of rw at the line of the commit (and an error).
func (b *Log) build(ctx context.Context, rw *rewrite) (string, error) {
	r := b.r
	var empty string // a commit of the empty tree, for a merge from nothing
	emptyCommit := func() (string, error) {
		if empty != "" {
			return empty, nil
		}
		tree, err := r.gitIn(ctx, "", nil, "mktree")
		if err != nil {
			return "", err
		}
		empty, err = r.gitIn(ctx, "", nil, "commit-tree", tree, "-m", "empty")
		return empty, err
	}
	// pick puts the changes paths of c (all of them for nil) onto cur (""
	// for nothing yet): the tree, or the files that conflict.
	pick := func(cur string, c *commit, paths []string) (string, []string, error) {
		base := c.parent
		if base == "" {
			e, err := emptyCommit()
			if err != nil {
				return "", nil, err
			}
			base = e
		}
		theirs := c.hash
		if paths != nil {
			var err error
			if theirs, err = b.partial(ctx, c, base, paths); err != nil {
				return "", nil, err
			}
		}
		ours := cur
		if ours == "" {
			e, err := emptyCommit()
			if err != nil {
				return "", nil, err
			}
			ours = e
		}
		cmd := exec.CommandContext(ctx, "git", "-C", r.top, "merge-tree", "--write-tree", "--name-only", "--no-messages",
			"--merge-base="+base, ours, theirs)
		cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
		out, err := cmd.Output()
		f := strings.Split(strings.TrimSpace(string(out)), "\n")
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 && len(f) > 0 {
				return "", f[1:], nil
			}
			msg := err.Error()
			if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
				msg = strings.TrimSpace(string(ee.Stderr))
			}
			return "", nil, fmt.Errorf("git merge-tree (git 2.40 or later is needed): %s", msg)
		}
		return f[0], nil, nil
	}

	cur := rw.base
	for _, nc := range rw.news[rw.from:] {
		// Reused as it is: the same changes on the same parent.
		if len(nc.fixups) == 0 && len(nc.items) == 1 && nc.items[nc.own] == nil &&
			nc.message == "" && nc.own.parent == cur {
			if _, ok := nc.items[nc.own]; ok {
				cur = nc.own.hash
				continue
			}
		}
		origins := make([]*commit, 0, len(nc.items))
		for _, c := range rw.old {
			if _, ok := nc.items[c]; ok {
				origins = append(origins, c)
			}
		}
		at, tree := cur, ""
		for k, c := range origins {
			t, conflicts, err := pick(at, c, nc.items[c])
			if err != nil {
				rw.refuse(nc.line, "%v", err)
				return "", err
			}
			if conflicts != nil {
				msg := fmt.Sprintf("conflict: the changes of %s to %s do not apply on what comes before them in the new history",
					c.short, strings.Join(conflicts, ", "))
				if c != nc.own {
					msg += " (into " + nc.own.short + ")"
				}
				rw.refuse(nc.line, "%s", msg)
				return "", fmt.Errorf("%s", msg)
			}
			tree = t
			if k < len(origins)-1 {
				args := []string{"commit-tree", t, "-m", "goda-filer: on the way"}
				if at != "" {
					args = append(args, "-p", at)
				}
				if at, err = r.gitIn(ctx, "", nil, args...); err != nil {
					return "", err
				}
			}
		}
		h, err := b.commitAs(ctx, nc, tree, cur)
		if err != nil {
			rw.refuse(nc.line, "%v", err)
			return "", err
		}
		cur = h
	}
	return cur, nil
}

// partial is a commit on base of the changes paths of c only.
func (b *Log) partial(ctx context.Context, c *commit, base string, paths []string) (string, error) {
	r := b.r
	t, err := r.diff(ctx, c)
	if err != nil {
		return "", err
	}
	idx, err := os.CreateTemp("", "goda-filer-index-*")
	if err != nil {
		return "", err
	}
	idx.Close()
	os.Remove(idx.Name()) // git makes it
	defer os.Remove(idx.Name())
	env := []string{"GIT_INDEX_FILE=" + idx.Name()}
	if _, err := r.gitIn(ctx, "", env, "read-tree", base); err != nil {
		return "", err
	}
	const zero = "0000000000000000000000000000000000000000"
	var info strings.Builder
	for _, p := range paths {
		ch := t.files[p]
		if ch == nil {
			continue
		}
		if ch.status == 'R' {
			fmt.Fprintf(&info, "0 %s\t%s\n", zero, ch.orig)
		}
		if ch.status == 'D' {
			fmt.Fprintf(&info, "0 %s\t%s\n", zero, p)
		} else {
			fmt.Fprintf(&info, "%s %s\t%s\n", ch.mode, ch.blob, p)
		}
	}
	if _, err := r.gitIn(ctx, info.String(), env, "update-index", "--index-info"); err != nil {
		return "", err
	}
	tree, err := r.gitIn(ctx, "", env, "write-tree")
	if err != nil {
		return "", err
	}
	return r.gitIn(ctx, "", nil, "commit-tree", tree, "-p", base, "-m", "goda-filer: part of "+c.short)
}

// commitAs makes the commit of nc: its tree, on parent ("" for none), with
// the author and the message of nc.own, byte for byte (the raw commit, not
// a format of git log, which adds a newline), or nc's message (ended with
// a newline).
func (b *Log) commitAs(ctx context.Context, nc *newCommit, tree, parent string) (string, error) {
	r := b.r
	raw, err := r.git(ctx, "cat-file", "commit", nc.own.hash)
	if err != nil {
		return "", err
	}
	header, msg, _ := strings.Cut(string(raw), "\n\n")
	var env []string
	for _, h := range strings.Split(header, "\n") {
		switch {
		case strings.HasPrefix(h, "author "):
			// "author Name <email> 1700000000 +0900"
			a := strings.TrimPrefix(h, "author ")
			lt, gt := strings.LastIndexByte(a, '<'), strings.LastIndexByte(a, '>')
			if lt < 0 || gt < lt {
				return "", fmt.Errorf("%s: cannot read the author", nc.own.short)
			}
			env = append(env, "GIT_AUTHOR_NAME="+strings.TrimSpace(a[:lt]), "GIT_AUTHOR_EMAIL="+a[lt+1:gt],
				"GIT_AUTHOR_DATE="+strings.TrimSpace(a[gt+1:]))
		case strings.HasPrefix(h, "encoding "):
			// The message stays in its encoding, and says so.
			env = append(env, "GIT_COMMIT_ENCODING="+strings.TrimPrefix(h, "encoding "))
		}
	}
	if nc.message != "" {
		msg = nc.message
		if !strings.HasSuffix(msg, "\n") {
			msg += "\n"
		}
	}
	args := []string{"-c", "i18n.commitEncoding=" + encodingOf(env), "commit-tree", tree, "-F", "-"}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	return r.gitIn(ctx, msg, env, args...)
}

// encodingOf is the encoding of the message the environment of commitAs
// says (UTF-8 when none).
func encodingOf(env []string) string {
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, "GIT_COMMIT_ENCODING="); ok {
			return v
		}
	}
	return "UTF-8"
}

// gitIn runs git with stdin and more environment, and gives its output
// trimmed.
func (r *repo) gitIn(ctx context.Context, stdin string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", r.top}, args...)...)
	cmd.Env = append(append(os.Environ(), "GIT_OPTIONAL_LOCKS=0"), env...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.Output()
	if err != nil {
		msg := err.Error()
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			msg = strings.TrimSpace(string(ee.Stderr))
		}
		return "", fmt.Errorf("git %s: %s", args[0], msg)
	}
	return strings.TrimSpace(string(out)), nil
}

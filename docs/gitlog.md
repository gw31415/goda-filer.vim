# gitlog: backends of the Git history

For AI agents. The built-in plugin `plugins/gitlog` gives three backends
for Git history. The tree and the change list are read-only: rewriting
their lines cannot be saved. The commit list rewrites history when lines
are reordered or rewritten and saved (see "Rewriting history").

| domain (example) | opens                              | spec                            |
| ---------------- | ---------------------------------- | ------------------------------- |
| `gitlog`         | the commits of HEAD (newest first) | `gitlog:/path/to/repo`          |
| `gittree`        | the whole tree of a commit         | `gittree:/path/to/repo:main`    |
| `gitdiff`        | only the files a commit changed    | `gitdiff:/path/to/repo:a1b2c3d` |

## Setup

In `main.go`, write the three domain names in `gitlog.Domains` and add its
`Openers()` (the bundled `config/main.go` does not: it has only `local` and the trash). The names are used to go
from a commit line to its tree, and from the parent of a tree or change
list back to the list. The backend colors the changed files' letters and
the branch/tag names itself (`backend.SelfMarker`). Commit lines carry the
mark kind `commit` (`Mark.Kind`), so a Lua icon plugin can pick an icon
with `e.kind == 'commit'`.

```go
opts := godafiler.Options{
	Backends: map[string]backend.Opener{"local": local.Opener()},
	Markers:  []plugins.Marker{git.New()},
}
maps.Copy(opts.Backends, gitlog.Domains{Log: "gitlog", Tree: "gittree", Changes: "gitdiff"}.Openers())
host.Main(godafiler.Plugin(opts))
```

The list shows the newest 1000 commits (`gitlog.DefaultMax`); `Domains.Max`
changes it, a negative number lists all.

Open with a directory inside the work tree as an absolute path (or `~/…`):
`goda_filer#open('gitlog:' .. getcwd())`. `gittree` and `gitdiff` take
`repository:revision`, any revision naming a commit (`main`, `v1.0`,
`HEAD~2`). It is fixed to the commit when opened, and the buffer name uses
the short hash (`gittree:/path/to/repo:a1b2c3d:`, below it
`gittree:/path/to/repo:a1b2c3d:sub`). A repository path cannot contain
`:`.

## Appearance

One commit a line. The text is the first line of the message (subject);
the date is before it and the short hash after it as decoration (then
branches and tags if any). The order is `git log`'s. Commits are
directories, closed at first. Opening one (`(goda-filer-expand)`) shows
the files that commit changed as a tree below it (same as `gitdiff`).

```text
2026-12-07 Add the log      a1b2c3d/ (HEAD -> main)
  plugins/
    gitlog.go               A
  README.md                 M
2026-12-06 Fix the indent   9f8e7d6/
```

Entering a commit line (`(goda-filer-open)`, `<CR>` by default) opens the
commit's whole tree (`gittree`). The tree and the change list are two views
of one commit whose specs differ only in the domain
(`gittree:/repo:a1b2c3d:sub` and `gitdiff:/repo:a1b2c3d:sub`). How to switch
between them is the user's: rewrite the domain and `goda_filer#open()`.
From either, `(goda-filer-parent)` above the root goes back to the commit
list with the cursor on that commit.

The commit keeps its own change lines and enters the tree as a jump
(`Neighbor.Enter`), not a nest (`backend.Nester`, `plugins.md`): the
rewrite edits the change lines as the log's own (moved between commits,
dropped), and nesting the read-only `gitdiff` or `gittree` there would take
them away. The whole tree is another view of the commit, not what the
commit holds in the log.

```text
old/
  d.txt     D
sub/
  b.txt     R ← b.txt
  c.txt
a.txt       M
new.txt     A
```

Highlights in the commit list: date (`GodaFilerGitDate`, default
`Number`), a subject prefix such as `nvim:`, `feat(ui):`, `Revert`
(`GodaFilerGitScope`, `Type`), hash (`GodaFilerGitHash`, `Identifier`),
branches and tags (`GodaFilerGitRefs`, `Special`). The old Japanese doc
said commit lines get a commit icon (`GodaFilerGitCommit`, nf-oct-git_commit);
no such group or icon exists in the code (checked 2026-12-09): commits
only carry `Kind = "commit"` for icon plugins.

Changed files show the letter of `git diff --name-status` after the name
(against the first parent; everything is `A` in the first commit).
Renamed files show the old name too. Files deleted by the commit are shown
in the tree.

Opening a file reads the commit's contents (a deleted file: the parent's).
There is no local path, so `open_file()` reads it (no write-back). The
filetype is detected from the path inside the tree (`Makefile` too), so
Treesitter and the like color it as an ordinary file. Hover in the commit
list (built-in language server) shows the commit's `git show` (author,
date, message, changed files).

`git log` is reused for 0.5 s. Commit contents never change, so they are
cached.

## Rewriting history

The commit list (`gitlog`) is editable. Move, rewrite or delete lines and
`:w`: HEAD's history is rewritten accordingly (what `git rebase -i` does).
The confirmation window always comes first.

| edit                                                                 | meaning                                                       |
| -------------------------------------------------------------------- | ------------------------------------------------------------- |
| swap commit lines (`dd` a closed commit, `p`)                        | reorder                                                       |
| rewrite a line (the message's first line)                            | reword (only the first line replaced, the rest kept)          |
| rewrite the whole message with `set_label()` (example below)         | reword (multi-line subject and body too)                      |
| put a commit line right below another, open, commit                  | fixup (into that commit; the put commit's message is dropped) |
| put a file (or directory) line below another commit at the same path | move that change into that commit                             |
| delete a commit line                                                 | drop the commit                                               |
| delete a file (or directory) line                                    | drop that change from the commit                              |

File lines are put without changing their path. If the target commit has
no such directory, move the directory line with it, or write a new
directory line such as `sub/` and put it below. Lines of closed commits and
closed directories move with their hidden contents. `dd` of only the line
of an open commit leaves its file lines under the commit above (saving
that as is stops, because the commit would be empty).

These are stopped by a diagnostic before the save, and nothing changes:

- an empty first line, rewriting the message of a commit being fixed up
- duplicated lines, new commit lines, rewriting or adding file lines,
  placements that change a path, a file at the top level
- a commit left with no change (drop it, or put it below another to fix it
  up)
- merges among the rewritten commits
- rewriting pushed commits (already in a remote branch, `refs/remotes`),
  only when `Domains.Pushed` is `gitlog.PushedRefuse` (no confirmation
  window then)
- in the middle of rebase, merge, cherry-pick, revert, bisect
- conflicts: new commits are built in memory before the save, from the
  oldest changed one (`git merge-tree`, needs Git 2.40+). If a change does
  not apply, the commit line shows which commit and which file

Rewriting pushed commits, unless `gitlog.PushedRefuse`, always shows
`warning: … is pushed already` and that a force push is needed in the
confirmation window, whatever the settings. `Domains.Pushed` switches the
diagnostics while editing (built-in language server).

| `Domains.Pushed`              | diagnostic while editing | save                             |
| ----------------------------- | ------------------------ | -------------------------------- |
| `gitlog.PushedWarn` (default) | warning                  | warns in the confirmation window |
| `gitlog.PushedAllow`          | none                     | warns in the confirmation window |
| `gitlog.PushedRefuse`         | error                    | refused (no confirmation window) |

```go
gl := gitlog.Domains{Log: "gitlog", Tree: "gittree", Changes: "gitdiff", Pushed: gitlog.PushedRefuse}
```

Other refusals (conflicts and the like) are found at the save.

The save moves HEAD (its branch) to the new commit and leaves the old HEAD
in `ORIG_HEAD`. Undo with `git reset --keep ORIG_HEAD` (also in the
reflog). When the new HEAD's tree equals the old one (reorder, reword,
fixup, moving changes), the work tree and index are not touched and
uncommitted changes stay. Otherwise (something dropped) `git reset --keep`
changes the work tree and stops if a changed file has local changes, and
what was staged stays staged: the staged changes are put over the new HEAD,
and the save is refused when one of them does not apply there.
Messages of rebuilt commits are kept byte for byte (body, indent, lines
starting with `#`, trailers such as `Signed-off-by:`, encoding). Rewriting
a line replaces only the first line of the message.

The list shows only first lines. Editing a whole message (multi-line
subject, body) is not built in; build it with two Lua functions of the
filer (usable with any `Labeled` backend):

- `require('goda_filer').label(buf, lnum)`: the whole message of that line's
  commit (the text set with `set_label` and not saved yet, if any; a
  rewritten first line is included)
- `require('goda_filer').set_label(buf, lnum, text)`: set the whole message
  to `text`. The list line becomes its first line (an undoable change) and
  the filer buffer becomes modified (even if only the body changed)

History is rewritten by the filer's `:w`, through the confirmation window
together with other edits. The message is kept as written (a final newline
is added if missing). A `text` without a first line is stopped by a
diagnostic.

Example: edit the cursor line's message in a split buffer and `:w` back
into the list.

```lua
vim.keymap.set('n', 'cm', function()
  local filer, buf = require('goda_filer'), vim.api.nvim_get_current_buf()
  local e = filer.entry()
  local whole, err = filer.label(buf, e and e.lnum)
  if not whole then return vim.notify(err) end
  vim.cmd('split')
  local mb = vim.api.nvim_create_buf(false, true)
  vim.api.nvim_win_set_buf(0, mb)
  vim.bo[mb].buftype, vim.bo[mb].bufhidden = 'acwrite', 'wipe'
  vim.api.nvim_buf_set_name(mb, 'message://' .. e.spec)
  vim.api.nvim_buf_set_lines(mb, 0, -1, false, vim.split(vim.trim(whole), '\n'))
  vim.bo[mb].filetype, vim.bo[mb].modified = 'gitcommit', false
  vim.api.nvim_create_autocmd('BufWriteCmd', { buffer = mb, callback = function()
    -- write to the same commit's line even if the list lines moved
    for _, x in ipairs(filer.entries(buf)) do
      if x.id == e.id then
        local text = table.concat(vim.api.nvim_buf_get_lines(mb, 0, -1, false), '\n') .. '\n'
        local ok, msg = filer.set_label(buf, x.lnum, text)
        if ok then vim.bo[mb].modified = false else vim.notify(msg) end
        return
      end
    end
    vim.notify('the commit is not in the list any more')
  end })
end, { buffer = true })
```

Author and author date stay as in the original commit; the committer
becomes now (as `git rebase`). Signatures are removed.

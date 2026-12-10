# gitstatus: the backend of a Git change list

For AI agents. The built-in plugin `plugins/gitstatus` is a backend that
lists the changes of a Git work tree like `git status`. It opens in the
filer like any directory. Each line's text is the file's two status
letters; rewriting them and saving runs Git operations: stage, unstage,
discard. Lines never move.

## Setup

List it as a domain in the configuration module's `main.go`. The backend
colors its own letters (`backend.SelfMarker`, ahead of `git.New()`'s marks,
so a status never shows twice).

```go
Backends: map[string]backend.Opener{
	"local":     local.Opener(),
	"gitstatus": gitstatus.Opener(), // gitstatus:/path/to/repo
},
Trashes: []plugins.Trash{trash.New()},
Markers: []plugins.Marker{git.New()},
```

Open with a directory inside the work tree as an absolute path (or `~/…`):
`goda_filer#open('gitstatus:' .. getcwd())`. From any directory it lists
the whole work tree. Buffer names: `gitstatus:/path/to/repo:` and below it
`gitstatus:/path/to/repo:sub`.

## Appearance

A tree of the changed files only, one file a line. Directories start
closed as in other buffers. To open all at first, run `expand_all` from
`User GodaFilerRead` (example in `behavior.md`); `zR` opens all too.

```text
sub/        2
  MM c.txt
  .D d.txt
M. a.txt
.M b.txt
?? new.txt
```

The text is the two letters of `git status --short` with blanks as `.`:
first the index, second the work tree. The file name is only virtual text
after the line and cannot be edited (the backend is an `Info.Labeled`
`backend.Editor`; see `plugins.md`). Directory lines have no letters; the
count of files inside follows them. Ignored files are not shown.

Opening a file (`local_path` of `entry()`) opens the work tree file
itself. A file deleted in the work tree has no local path, so the index
contents (HEAD's, if gone from the index too) are read, without write-back.
Diffs are left to the user's own maps using `entry()`.

## Completion and meaning of letters

`gitstatus` is a `backend.Guide`, so the built-in language server offers
the two letters through LSP completion and their meaning on hover
(`behavior.md`).

- Completion: only letters the file can change to from its current state,
  with what each does (for `.M`: `M.` stage, `..` discard the work tree
  change (cannot be undone), `.M` as it is). A candidate replaces both
  letters. Nothing happens until the save.
- Hover: the meaning of the letters on the cursor line (`M.` staged:
  modified, work tree: none; `??` untracked; `UU` conflict: both
  modified, …).

## What a save does

| edit                                                                                                                | Git operation                                                                                                                                                               | undoable |
| ------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- |
| first letter from `.` to a letter (`.M` → `M.`, `??` → `A.`, `.D` → `D.`)                                           | `git add -A` (stage)                                                                                                                                                        | yes      |
| first letter from a letter to `.` (`M.` → `.M`, `A.` → `..`); a newly added file may also become `??` (`A.` → `??`) | `git restore --staged` (unstage; before the first commit `git rm --cached`); a newly added file goes back to untracked                                                      | yes      |
| second letter to `.` in a partly staged file (`MM` → `M.`, `AM` → `A.`)                                             | `git add -A` (stage the rest)                                                                                                                                               | yes      |
| second letter to `.` where the first is `.` (`.M` → `..`)                                                           | `git restore --worktree` (discard the work tree change)                                                                                                                     | no       |
| both to `.` (`MM` → `..`)                                                                                           | unstage, then discard                                                                                                                                                       | no       |
| first letter of a conflict to a letter (`UU` → `M.`)                                                                | `git add` (mark resolved; fix the file first)                                                                                                                               | yes      |
| delete the line                                                                                                     | back to HEAD (`git restore --source=HEAD --staged --worktree`); a file not in HEAD (newly added) is removed; an untracked file is deleted (to the trash if a trash accepts) | no       |
| delete a directory line                                                                                             | every file inside back to HEAD; new and untracked files inside deleted permanently                                                                                          | no       |

Staging turns the work tree letter into `.`, unstaging brings a work tree
letter (`M.` → `.M`). Either may be written as is.

`MM` → `M.` gives the same letters whether the rest is staged or the work
tree change discarded. It is defined as the undoable one (stage), so there
is no way to discard only the work tree change of a partly staged file
(unstaging to `.M` puts both changes in the work tree).

Other rewrites (other letters, a single letter, untracked to `..`, a new
file with work tree changes to `..`, …), adding, duplicating or moving
lines, and writing letters on a directory line are stopped by a diagnostic
before the save; nothing changes.

An operation that cannot be undone (discard, delete a line) always goes
through the confirmation window. Staging and unstaging only follow
`g:goda_filer_confirm` like other saves (the backend is `Cheap`, so the
plan is `simple`). The confirmation window lists per file what happens,
e.g. `stage a.txt`.

The result of `git status` is reused for 0.5 s and read again on every
change.

## Design notes

The author wanted the Git status as a backend to look at changes, not as
sign column marks, and chose to make it feel natural as a file operation
rather than to copy GinStatus. Lines must not jump to another group when
staged; that is why the status is the editable label and the name is
decoration.

The status nests nothing and has no `Neighbor` (2026-12-10, with the nests
of `plugins.md`): a line is a file of the work tree opened as that file,
not another backend's root, and the work tree (`local:`) is the same place
seen whole, not something a status entry holds. Going between the two is
the user's configuration, as between a commit's tree and its changes.

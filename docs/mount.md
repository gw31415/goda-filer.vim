# mount: open entries in OS applications

For AI agents. An entry with no local path (an rclone remote, an archive,
ssh, a file of a commit) cannot be opened by an OS application as is (`gx`
opens only entries with `local_path`). The `mount` plugin mounts a spec on
a local directory and returns the path. It is not part of the core; the
configuration's `main.go` chooses whether to use it.

Where to mount the root and when to unmount are never decided by the
plugin: the caller (the user's config) says so on every call. No keys are
mapped.

## Setup

Call `mount.Run` before `host.Main` in `main.go` (the bundled
`config/main.go` does not: it has only `local` and the trash). The same binary becomes the mount process when
started for a mount. Pass the trashes, and deletes inside the mount go to
the same trash as the filer's.

```go
opts := godafiler.Options{ /* … */ }
mount.Run(opts.Backends, opts.Trashes...) // started as the mount process: does not return
host.Main(godafiler.Plugin(opts))
```

Mounts use rclone's VFS, with a layer of our own between the VFS and the
OS to expose per-entry permissions (read-only). Linux: FUSE (needs
`fusermount3` or `fusermount` and `/dev/fuse`). macOS: a localhost NFS
server mounted by the OS NFS client (no sudo, no macFUSE).

## Functions

```lua
local m = require('goda_filer.mount')
m.open(target, { root = spec, keep = keep })        -- mount, then vim.ui.open
m.path(target, { root = spec, keep = keep }, function(path, err) end)  -- the path only
m.unmount(spec)                                      -- unmount spec
m.unmount_all()                                      -- unmount everything
m.list()                                             -- {root, dir, pid, busy, last_used, holds}
```

- `target`: an entry of `require('goda_filer').entry()` or a spec. An
  entry with `local_path` is that path, with no mount.
- `root` (required): the spec to mount: `target` itself or a spec above it
  (the filer's root: `require('goda_filer').info().spec`). A file as root
  becomes a directory showing only that file (files created inside the
  mount are visible, for applications that save by writing a temporary
  file and replacing).
- `keep` (required): when to unmount.
  - `'nvim'`: when this Neovim exits.
  - `'10m'`, `'30s'`, `'2h'` (a number: seconds): after that long unused.
    "Used" means a file inside is open for reading or writing, or written
    data is not sent yet. stat and listing do not count; a file opened and
    not read yet does not count.
    macOS (NFS) has no open/close, so the time runs from the last read or
    write. While the OS caches what it read it does not ask the mount, so
    it may unmount with a file still open.
  - `'unmount'`: until `unmount()` (survives Neovim).

Mounting the same root again reuses the mount and adds the `keep`. A mount
lasts until every `keep` ends (the longest wins).

A mount is a process detached from Neovim, with a directory per root under
`$TMPDIR/goda-filer-<uid>/mnt/` (`goda-filer-<uid>` must be the user's own
and 0700, else no mount or list). Unmounting removes the mount point (an
application saving later gets an error instead of silently writing to a
local directory). A mount left by a crashed process is unmounted when the
same root is mounted next.

## Differences from the filer's rules

What the filer refuses is refused inside the mount too.

| what                                                                            | in a mount                                                                                                                                                     |
| ------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| read-only backend (`Info.ReadOnly`: `gittree:`, `gitdiff:`, archives)           | mounted read-only; write, create, delete, rename fail at once                                                                                                  |
| labeled backends (`Info.Labeled`: `gitstatus:`, `gitlog:`) and `backend.Editor` | the filer saves those only through the Editor's Check, so they are mounted read-only                                                                           |
| read-only file (`Entry.ReadOnly`)                                               | shown with mode 0444; writing fails at once (Linux at open for writing, macOS at the write). Delete and rename work if the parent is writable, as in the filer |
| read-only directory (`Entry.ReadOnly`)                                          | shown with mode 0555; create, delete, rename, move out fail at once. Writing files inside depends on each file                                                 |
| what still could not be saved                                                   | written to `failed` in the state directory; shown red in the mount list                                                                                        |
| delete                                                                          | to the same trash as the filer (given to `mount.Run`); none accepting: permanent                                                                               |

Unlike the filer:

- No confirmation window (these are OS application operations).
- The filer never overwrites an existing file; a mount does (for
  applications saving). A rename over a file with an ID or a Ref
  (`Entry.ID`, `Entry.Ref`: rclone, Drive) writes the source's bytes over
  it (`Put` with `Overwrite`) and removes the source, so the entry keeps
  its ID and revisions; a remove and a move would make another entry,
  and a Ref (`name@ID`) is no name to make one by.
- Entries of a repeated name are under their Refs (`name@ID`).
- A directory that holds the root of another domain (`backend.Nester`,
  `backend.LocalNester`: a repository of ghq, a line of the mount list)
  is the directory its backend lists, empty for ghq: the mount does not
  open what it holds. Open the root it holds instead (a clone is a local
  directory).

## The mount list

`mount.ListOpener()` is a backend that opens the list of mounts (of every
Neovim) as a filer buffer. Give it a domain in `main.go` (the bundled one
uses `mounts`).

```go
Backends: map[string]backend.Opener{
	"local":  local.Opener(),
	"mounts": mount.ListOpener(), // mounts: lists the mounts
},
```

- The line text is the mounted root's spec, followed by when it unmounts
  (`nvim <pid>`, `10m0s`, `unmount`) and `in use` when used.
- A line nests the mounted spec (`backend.Nester`, see `plugins.md`):
  expanding it shows the root of that spec (not the mount point) in place,
  edited and saved with the rest of the buffer; opening it (`<CR>`,
  `(goda-filer-open)`) opens that root, whose parent is the list. It used to
  be a jump (`Neighbor.Enter`); a mount's contents are what is in it, so a
  nest fits. Deleting the line unmounts; what is nested is not deleted.
- Delete a line and `:w`: that mount is unmounted (even with open files).
  The confirmation window comes first.
- Lines cannot be added, rewritten or moved (mounting is done with the Lua
  functions).
- The list is not re-read by itself: `<Plug>(goda-filer-refresh)` or
  `:edit`.

## Events

- `User GodaFilerMount` (`data`: `{root, dir}`): a mount became usable
  (also when reused).
- `User GodaFilerUnmount` (`data`: `{root}`): a mount this Neovim used was
  unmounted (however it happened).

## Example

`gx` that mounts the whole root for HTML (so relative images show) and the
entry alone otherwise; unmount with Neovim.

```lua
vim.keymap.set('n', 'gx', function()
  local e = require('goda_filer').entry()
  if not e then return end
  local root = e.name:match('%.html?$') and require('goda_filer').info().spec or e.spec
  require('goda_filer.mount').open(e, { root = root, keep = 'nvim' })
end, { buffer = true })
```

## Design notes

A change to the core that breaks compatibility with the mount is rejected
(author's rule). The mount reuses the backends, the trash and the
read-only rules of the filer, so the same edit means the same thing in both.

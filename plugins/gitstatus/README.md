# gitstatus

A built-in plugin of [goda-filer.vim](../../README.md). It opens the changes of a Git work tree as a list, and you edit the staging area by rewriting the letters of each line.

English | [日本語](README.ja.md)

## Features

- A list with the same two letters as `git status --short`
- Stage and unstage by rewriting the letters
- Discard changes by deleting lines (this cannot be undone, so it always asks)

## Usage

```vim
edit goda-filer:///gitstatus:~/src/proj
```

| Edit            | Result                       |
| --------------- | ---------------------------- |
| `.M` to `M.`    | Stage                        |
| `M.` to `.M`    | Unstage                      |
| `.M` to `..`    | Discard the work tree change |
| Delete the line | Restore it to HEAD           |

Save with `:w`.

## Setup

Add it to `Backends` in `main.go` of the configuration module. The default [`config/main.go`](../../config/main.go) does not include it.

```go
import "github.com/gw31415/goda-filer.vim/plugins/gitstatus"

Backends: map[string]backend.Opener{
	"gitstatus": gitstatus.Opener(),
},
```

## Documentation

See `:help goda-filer-gitstatus` (Japanese: `:help goda-filer-gitstatus@ja`).

# docs/ (for AI agents)

English notes for AI agents working on goda-filer.vim. Users read
`README.md` / `README.ja.md` and `:help goda-filer` (`doc/goda-filer.txt`,
`doc/goda-filer.jax`) instead, and Go plugin authors read
`:help goda-filer-go-plugins` (`doc/goda-filer-go-plugins.txt`, `.jax`).
Authority: code, then the help, then these notes; fix a note that
disagrees with the code.

| file                 | what it holds                                                                                                                     |
| -------------------- | --------------------------------------------------------------------------------------------------------------------------------- |
| `design.md`          | the author's design principles and the reasons (no setup(), no user commands, declarative plugins, oil.nvim editing model, scope) |
| `behavior.md`        | fine-grained behavior: saving, put, undo, buffer names, `replace`, lazy loading, choosing backends                                |
| `plugins.md`         | the Go and Lua plugin APIs, backend capabilities, architecture, tests                                                             |
| `gitstatus.md`       | the `gitstatus:` backend                                                                                                          |
| `gitlog.md`          | the `gitlog:`, `gittree:`, `gitdiff:` backends and history rewriting                                                              |
| `mount.md`           | mounting entries for OS applications, the `mounts:` list                                                                          |
| `vim.md`             | the Vim adapter and how Vim differs from Neovim                                                                                   |
| `doc-conventions.md` | how README, doc and docs are split, and the conventions they follow (with the repositories they are based on)                     |

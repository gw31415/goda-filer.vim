# Documentation conventions of goda-filer

For AI agents editing the documentation. The repository has three kinds of
documents, with different readers. Keep each in its lane.

| file                                        | reader            | language           | content                                                                                                                              |
| ------------------------------------------- | ----------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------------------ |
| `README.md` / `README.ja.md`                | new users         | English / Japanese | pitch, demo GIF, features, requirements, install, quick start, minimal config, pointer to `:help`                                    |
| `doc/goda-filer.txt` / `doc/goda-filer.jax` | users             | English / Japanese | every publicly exposed spec, in Vim help syntax                                                                                      |
| `doc/goda-filer-go-plugins.txt` / `.jax` | Go plugin authors | English / Japanese | the Go plugin API (backends, trashes, markers), a first backend, distributing and testing; warns that the API changes without notice |
| `docs/*.md`                                 | AI agents         | English only       | design principles, rationale, internals, details the help leaves out                                                                 |
| `plugins/<name>/README.md` / `README.ja.md` | new users         | English / Japanese | one built-in plugin: what it does, a usage line, how to enable it, pointer to its help                                               |
| `doc/goda-filer-<name>.txt` / `.jax`        | users             | English / Japanese | everything public about one built-in plugin                                                                                          |

## Split between the main docs and the built-in plugins

The author's decision (2026-12-09): the default build includes only
`local` and `trash` (done in `config/main.go`); the other built-in plugins (rclonefs, git, gitstatus,
gitlog, mount) are introduced in a line each in the main README, with a link
to their own README, and their details live in their own help file, not in
the main help. The author asked for them in this repository:
`plugins/<name>/README{,.ja}.md` and `doc/goda-filer-<name>.{txt,jax}`.

- Main help keeps: opening and saving, the interface, the language server,
  the configuration module, Lua plugins, Vim, and `local`
  (`*goda-filer-local*`). Its BUILT-IN PLUGINS section (`*goda-filer-backends*`)
  lists every built-in plugin with a link.
- A plugin help file has INTRODUCTION (tag `*goda-filer-<name>*`), SETUP
  (the main.go lines), and its own sections. It keeps the tags it had in
  the main help (`goda-filer-gitstatus`, `goda-filer-gitlog`,
  `goda-filer-mount`, `goda-filer-mounts`, `hl-GodaFilerGit*`,
  `goda_filer.mount.*()`, `GodaFilerMount`), so old links still resolve.
- The Git highlight groups are defined by lua/goda_filer/plugins/git.lua
  (always loaded) but documented in goda-filer-git (`*goda-filer-git-highlights*`).
- The mount Lua API (lua/goda_filer/mount.lua) is documented in
  goda-filer-mount, because it needs the Go plugin.
- Main help examples avoid plugin domains where a local one shows the same
  thing (g:goda_filer_bufname, GodaFilerRead).
- `config/main.go` has only `local` and `trash`. Each other plugin help's
  SETUP says the default does not include it (trash's says it does); the
  main help and README show a full `main.go` only as an example of adding
  them. Change the docs when the code changes, not before.
- Every Japanese file has its English translation with the same structure
  and tags: `doc/goda-filer.txt`, `doc/goda-filer-<name>.txt`,
  `README.md`, `plugins/<name>/README.md` and
  `doc/goda-filer-go-plugins.txt`.
- The Go plugin guide is in the help: `doc/goda-filer-go-plugins.jax`
  (English: `doc/goda-filer-go-plugins.txt`), the canonical document for
  the Go plugin API. It is kept in sync with
  the code by hand: when the backend, plugins or godafiler API changes,
  update both. The main help points to it from the configuration module
  section, and the READMEs from their Documentation section.
- `local` has no plugin README; the main README covers it.

The Japanese versions are written first and checked by the author; the
English ones are translations of them. When a public behavior changes,
update both help files and, if it is mentioned, both READMEs. Plain names
are English (`README.md`, `goda-filer.txt`); Japanese uses `.ja.md` and
`.jax`.

## Basis

Structures were chosen from what popular repositories actually do
(analysis on 2026-12-09, shallow clones), not from memory:

- Main set (README and doc): stevearc/oil.nvim, nvim-telescope/telescope.nvim,
  folke/lazy.nvim, echasnovski/mini.nvim (mini.files), junegunn/fzf.vim,
  tpope/vim-fugitive, lambdalisue/vim-fern, nvim-tree/nvim-tree.lua,
  stevearc/conform.nvim, Shougo/ddu.vim, vim-skk/skkeleton,
  lambdalisue/vim-gin.
- Japanese help (`.jax`): thinca/vim-quickrun, osyo-manga/vim-anzu,
  vim-skk/eskk.vim, thinca/vim-ref, monaqa/dial.nvim, machakann/vim-sandwich,
  machakann/vim-highlightedyank, machakann/vim-swap, osyo-manga/vim-over,
  previm/previm, lambdalisue/vim-kensaku, delphinus/skkeleton_indicator.nvim,
  vim-skk/skkeleton, vim-jp/vimdoc-ja.
- Multi-language READMEs: monaqa/dial.nvim, previm/previm,
  yuki-yano/zeno.zsh, yetone/avante.nvim, LazyVim/LazyVim, sharkdp/bat.
- Official rules: `:help help-writing` and `:help help-translated` in
  vim/vim and neovim/neovim `runtime/doc/helphelp.txt`.

## README

Observed: H1 plus a one-line tagline (12/12); demo GIF right after it,
before install (8/12); Requirements (9/12); Installation with one or two
managers (11/12; lazy.nvim in 5, vim-plug in 5, native packages in 4);
Quick start with the smallest working config plus one keymap (6/12); a
short config example plus a pointer to `:help` (full option dumps only in
3/12 long READMEs); pointer to the help (10/12). Short READMEs that hand
details to `:help` are 29–137 lines (skkeleton, lazy, gin, ddu, fugitive).

Rules here:

- Order: title and tagline, language switch line, GIF, Features (flat
  bullets, one line each), Requirements, Installation (lazy.nvim and one
  generic line for others), Quick start, Configuration (a few lines),
  Documentation (`:help goda-filer`), License.
- Language switch: the same reciprocal line at the top of both files,
  `English | [日本語](README.ja.md)` / `[English](README.md) | 日本語`
  (zeno.zsh, bat, avante style; current language unlinked).
- Keep it under ~120 lines. Everything exhaustive goes to the help.
- Japanese headings and wording follow Japanese READMEs of Vim/Neovim
  plugins (2026-12-09: monaqa/dial.nvim, delphinus/md-render.nvim,
  tadashi-aikawa/etoile.nvim, nabekou29/trev, yuki-yano/zeno.zsh,
  previm/previm, lambdalisue/vim-kensaku, amekusa/auto-input-switch.nvim,
  nekowasabi/hellshake-yano.vim, shabaraba/vibing.nvim): 特徴 (4 of 10;
  機能 2), 動作要件 ("要件" in 4; the rest scattered), インストール (all),
  使い方 (4; クイックスタート 2), 設定 (4), ドキュメント, ライセンス.
  Features are short noun phrases (dial.nvim, zeno.zsh), not sentences.
  File operations use etoile.nvim's words (作成・移動・リネーム・コピー・削除).
  The author asked for these terms over our own wording.
- README.ja.md is written in です・ます (9 of the same 10; only etoile.nvim
  is plain). The help (.jax) stays in plain form. Leave out what the reader
  infers from the code or the GIF (the author asked to cut such lines).

## Help files (`doc/`)

Official syntax (helphelp.txt):

- Line 1: `*goda-filer.txt*<Tab>{short description}` (listed in
  `local-additions`).
- `*tag*` defines, `|tag|` links, `'option'` options, backticks code.
- h1: a line of 78 `=`, then a heading line with right-aligned tags. h2:
  the same with `-`. h3: UPPERCASE line. h4: a line ending in a space and
  `~`.
- Code blocks: a space and `>` (optionally `>vim`, `>lua`) at the end of the
  line before, `<` in column 1 after; indent the block (Neovim requires it).
- Last line, after a blank line: `vim:tw=78:ts=8:noet:ft=help:norl:`.
- tw 78, ts=8. Lines are at most 78 display columns (a CJK character is 2).

Formatting. The style files are checked in: `.editorconfig` (encoding,
line ends, indent per file type, 78 columns for help), `.luafmt.toml` and
`.luafmtignore` (EmmyLua's luafmt), `.rumdl.toml` (rumdl), and
`scripts/jaspace.py` (a space between Japanese text and the markup next to
it, in Markdown and in Vim help; it keeps help lines within 78 columns and
right-aligns the heading tags by display width). Run everything with:

```sh
scripts/format.sh           # format in place
scripts/format.sh --check   # change nothing; fail if anything would change
```

- Help: every `doc/goda-filer*.txt` and `.jax` (the main help and one per
  built-in plugin; the .txt is the English translation of the .jax, kept in
  step with the same tags). format.sh runs vimdoc-language-server 0.2.2
  with `--reflow never` (it has no config file, and its reflow joins
  Japanese lines with spaces), then jaspace.py. vimdoc-language-server
  counts a CJK character as one column when it right-aligns heading tags;
  jaspace.py aligns them again to column 78 by display width. It also takes
  an indented line that starts with a tag for a heading tag and drops the
  rest of the line (it deleted the HIGHLIGHTS tables in fe6b73f), so a table
  row that starts with a tag is not indented: the HIGHLIGHTS rows (and their
  header) start in column 1. Check links with `vimdoc-language-server check`
  (copy the .jax files as .txt into a temporary directory; it only reads
  .txt). Unresolved Neovim tags (vim.lsp.start() and the like) and
  |g:goda#workspace| (goda.vim's help) are expected.
- Lua: EmmyLua's formatter, the `luafmt` command of the emmylua_formatter
  crate (EmmyLuaLs/emmylua-analyzer-rust, the same project as emmylua_ls),
  0.25.1, with `.luafmt.toml`: the settings of gw31415/dotfiles (single
  quotes, 120 columns), but indented with two spaces, as this repository's
  Lua is. emmylua_ls takes the indent from the editor (Neovim's
  'expandtab' and 'shiftwidth'), which `.editorconfig` sets to the same two
  spaces. `.luafmtignore` lists the files it breaks: it moves
  the comma before a `--[[@as T]]` cast and writes `{ ... }[]` in
  `---@field` types as `{ ... } []` (host/meta.lua, nvim.lua, vim.lua), and
  test/run.lua does not settle (round 6 flips). Format those by hand.
- Go: gofmt.
- Markdown: rumdl (github.com/rvben/rumdl) with `.rumdl.toml`. Line
  length (MD013) is off, so it never rewraps prose: English docs are
  wrapped by hand, and the READMEs keep a paragraph on one line. Fenced code
  blocks name their language (`text` for plain output). Tables are left as
  written. Japanese text is not touched.
- README: README.md (English) and README.ja.md (Japanese), the same content;
  the demo is assets/demo.gif.

Observed structure (hand-written Vim script / denops docs: fern, gin, ddu,
skkeleton, fugitive; counts over all 12): CONTENTS (7) → INTRODUCTION (8)
→ REQUIREMENTS (5) → USAGE (5) → INTERFACE umbrella (4) with
COMMANDS (6), FUNCTIONS (10), KEY MAPPINGS (7), OPTIONS/VARIABLES (11),
AUTOCMDS/EVENTS (7), HIGHLIGHTS (5) → optional EXAMPLES → FAQ (2) →
COMPATIBILITY (ddu, skkeleton; dated breaking changes). Section tags
`*{plugin}-{section}*` (11/12). Entry tags: `*goda_filer#fn()*` for Vim
functions, `*goda_filer.fn()*` for Lua, `*g:goda_filer_x*` for variables,
`*<Plug>(goda-filer-x)*` for maps, `*hl-GodaFilerX*` for highlights (oil,
fern), bare `*GodaFilerRead*` for User autocmds (fern, gin). Entry layout:
tag right-aligned on its own line, signature at column 1, description
indented with a Tab (fugitive, fern, ddu, gin); options add `Default:`
(ddu, fern, gin, mini). Author and License lines under the header (6/12).

Sections used here, in order: CONTENTS, INTRODUCTION, REQUIREMENTS,
INSTALL, USAGE (specs, editing and saving, undo, buffer names), INTERFACE
(FUNCTIONS, KEY MAPPINGS, VARIABLES, AUTOCMDS, HIGHLIGHTS), then the
built-in parts specific to this plugin (LANGUAGE SERVER, BUILT-IN PLUGINS
with local, CONFIGURATION MODULE, LUA PLUGINS), VIM, FAQ (EXAMPLES as needed),
COMPATIBILITY. There are no commands, so no COMMANDS section (say so in
INTERFACE).

## Japanese help (`.jax`)

- `doc/goda-filer.jax` beside `doc/goda-filer.txt` (14/14 repos; same
  basename in 10/10 pairs). `:helptags` writes `tags-ja`; users pick it
  with `'helplang'` or `:help goda-filer@ja`.
- First line keeps the tag `*goda-filer.txt*` and translates the
  description (12/14; vimdoc-ja does the same). The non-ASCII first line
  makes Vim read the file as utf-8; no encoding line is needed.
- Tags are never translated: the same English tag set in both files
  (95–100% overlap in every pair). The official rule: "Do not translate
  the tags".
- Section headings stay English UPPERCASE (6/10 pairs) so both files line
  up; the prose is Japanese.
- Modeline identical to the English one (9/10 pairs).
- `doc/tags` and `doc/tags-ja` are generated; `.gitignore` has `doc/tags`
  (add `doc/tags-*`).

## `docs/`

English, for AI agents. Index in `docs/README.md`. Put here what the help
does not need: why a design was chosen, rejected alternatives, internals,
test notes, stale-claim warnings. Do not duplicate the help's reference;
link to `:help` tags instead.

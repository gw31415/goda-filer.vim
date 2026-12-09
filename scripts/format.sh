#!/bin/sh
# Format the whole repository with the committed style files.
#   scripts/format.sh          format in place
#   scripts/format.sh --check  change nothing; fail if anything would change
#
# Tools: gofmt, luafmt (EmmyLua's formatter, emmylua-analyzer-rust;
# .luafmt.toml, .luafmtignore), rumdl (.rumdl.toml),
# vimdoc-language-server (Vim help, with --reflow never: the paragraphs are
# wrapped by hand) and scripts/jaspace.py (spaces between Japanese text and
# markup, and the heading tags of the Japanese help right-aligned by display
# width, which vimdoc-language-server counts wrong).
set -eu
cd "$(dirname "$0")/.."
root=$(pwd)

docs=$(git ls-files '*.md' '*.jax' 'doc/*.txt')
help=$(git ls-files 'doc/*.jax' 'doc/*.txt')

# Format the help files given, in place: vimdoc-language-server, then
# jaspace.py to put back what it misaligns.
format_help() {
	# shellcheck disable=SC2068
	vimdoc-language-server --reflow never format $@ >/dev/null
	# shellcheck disable=SC2068
	python3 -B "$root/scripts/jaspace.py" $@ >/dev/null
}

if [ "${1:-}" = --check ]; then
	status=0
	test -z "$(gofmt -l .)" || { gofmt -l .; status=1; }
	luafmt --check --recursive . >/dev/null || { luafmt --list-different --recursive .; status=1; }
	rumdl check . || status=1
	# shellcheck disable=SC2086
	python3 -B scripts/jaspace.py --check $docs || status=1
	tmp=$(mktemp -d)
	trap 'rm -r "$tmp"' EXIT
	cp $help "$tmp"
	(cd "$tmp" && format_help *)
	for f in $help; do
		cmp -s "$f" "$tmp/$(basename "$f")" || { echo "$f"; status=1; }
	done
	exit $status
fi

gofmt -w .
luafmt --write --recursive .
rumdl fmt .
# shellcheck disable=SC2086
format_help $help
# shellcheck disable=SC2086
python3 -B scripts/jaspace.py $docs

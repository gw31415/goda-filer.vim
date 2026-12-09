#!/bin/sh
# Format the whole repository with the committed style files.
#   scripts/format.sh          format in place
#   scripts/format.sh --check  change nothing; fail if anything would change
#
# Tools: gofmt, luafmt (EmmyLua's formatter, emmylua-analyzer-rust;
# .luafmt.toml, .luafmtignore), rumdl (.rumdl.toml) and
# scripts/jaspace.py (spaces between Japanese text and markup). The Vim help
# is not run through vimdoc-language-server here: it would misalign the
# Japanese headings and drop table rows (see docs/doc-conventions.md).
set -eu
cd "$(dirname "$0")/.."

docs=$(git ls-files '*.md' '*.jax' 'doc/*.txt')

if [ "${1:-}" = --check ]; then
	status=0
	test -z "$(gofmt -l .)" || { gofmt -l .; status=1; }
	luafmt --check --recursive . >/dev/null || { luafmt --list-different --recursive .; status=1; }
	rumdl check . || status=1
	# shellcheck disable=SC2086
	python3 scripts/jaspace.py --check $docs || status=1
	exit $status
fi

gofmt -w .
luafmt --write --recursive .
rumdl fmt .
# shellcheck disable=SC2086
python3 scripts/jaspace.py $docs

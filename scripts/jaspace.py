#!/usr/bin/env python3
"""Put a space between Japanese text and the markup next to it.

Markdown (*.md): inline code (`...`), emphasis (**...**, *...*), ~~...~~
and links ([...](...)). Vim help (*.jax, *.txt): `...`, |link|, *tag*,
{arg}, <Key> and <Plug>(...), and 'option'. Fenced code blocks, help code
blocks (" >" ... "<") and the right-aligned tags of help headings are left
alone. Japanese full-width punctuation (、。（）「」・ and the like) needs no
space, so none is added next to it.

In help files a line that the spaces push past 78 display columns (a CJK
character counts as 2) is broken, and the rest goes to the front of the
next line of the same paragraph. The tags of every heading are right-aligned
to column 78 by display width, which vimdoc-language-server gets wrong for
Japanese headings (scripts/format.sh runs this script after it).

Usage: scripts/jaspace.py [--check] FILE...
  --check  change nothing; list the files that would change, exit 1 if any
"""
import re
import sys
import unicodedata

WIDTH = 78
# Japanese letters: hiragana, katakana (without the middle dot ・), the
# iteration marks and kanji. Punctuation is left out on purpose.
JA = '[々〆ぁ-ゖゝ-ゟァ-ヺー-ヿ㐀-䶿一-鿿豈-﫿]'
ja = re.compile(JA)

MD_TOKEN = re.compile(
    r'(`+)(?:(?!\1).)+?\1'                       # `code`, ``co`de``
    r'|\*\*[^*\s](?:[^*]*?[^*\s])?\*\*'          # **bold**
    r'|(?<![*A-Za-z0-9_])\*[^*\s](?:[^*]*?[^*\s])?\*(?![*A-Za-z0-9_])'  # *em*
    r'|~~[^~]+~~'                                # ~~del~~
    r'|!?\[[^\]\n]*\]\([^)\s]*\)'                # [text](url), ![alt](src)
)
HELP_TOKEN = re.compile(
    r'`[^`\n]+`'                                 # `code`
    r'|\|[^\s|]+\|'                              # |link|
    r'|\*[^\s*]+\*'                              # *tag*
    r'|\{[^\s{}]+\}'                             # {arg}
    r'|<[A-Za-z][-\w]*>(?:\([^)\s]*\))?'         # <CR>, <Plug>(name)
    r"|'[a-z][a-z0-9]+'"                         # 'option'
)


def width(s):
    n = 0
    for c in s:
        if c == '\t':
            n = (n // 8 + 1) * 8
        else:
            n += 2 if unicodedata.east_asian_width(c) in 'WF' else 1
    return n


def space(line, token):
    out = []
    pos = 0
    for m in token.finditer(line):
        a, b = m.span()
        out.append(line[pos:a])
        if a > 0 and ja.match(line[a - 1]):
            out.append(' ')
        out.append(m.group(0))
        if b < len(line) and ja.match(line[b]):
            out.append(' ')
        pos = b
    out.append(line[pos:])
    return ''.join(out)


def markdown(text):
    lines = text.split('\n')
    fence = None
    for i, line in enumerate(lines):
        m = re.match(r'\s*(```+|~~~+)', line)
        if m:
            if fence is None:
                fence = m.group(1)
            elif m.group(1).startswith(fence):
                fence = None
            continue
        if fence is None:
            lines[i] = space(line, MD_TOKEN)
    return '\n'.join(lines)


HEADING = re.compile(r'^(\S.*?)(\s{2,}(?:\*[^\s*]+\*\s*)+)$')
NO_BREAK_BEFORE = set('、。，．）」』】〉》・ー々ぁぃぅぇぉっゃゅょゎァィゥェォッャュョヮヵヶ'
                      '!?:;,.)]}%')
NO_BREAK_AFTER = set('（「『【〈《([{')


def wide(c):
    return unicodedata.east_asian_width(c) in 'WF'


def break_at(line):
    """The index to break line at so the first part fits, or None."""
    best = None
    for i in range(1, len(line)):
        if width(line[:i].rstrip()) > WIDTH:
            break
        a, b = line[i - 1], line[i]
        if b == ' ' or a == ' ':
            ok = b == ' '
        else:
            ok = (wide(a) or wide(b)) and b not in NO_BREAK_BEFORE \
                and a not in NO_BREAK_AFTER
            # Do not cut a markup token in two.
            ok = ok and not any(m.start() < i < m.end()
                                for m in HELP_TOKEN.finditer(line))
        if ok and line[:i].strip():
            best = i
    return best


def joiner(left, right):
    a, b = left[-1], right[0]
    if wide(a) and wide(b):
        return ''
    if a in NO_BREAK_AFTER or b in NO_BREAK_BEFORE:
        return '' if wide(a) or wide(b) else ' '
    if wide(a) != wide(b) and not (ja.match(a) or ja.match(b)):
        return ''  # full-width punctuation next to ASCII
    return ' '


def continues(prev, line):
    """Whether line is the next line of the paragraph prev is in."""
    if not line.strip() or line.startswith('<') or HEADING.match(line):
        return False
    indent = re.match(r'\s*', prev).group(0)
    return re.match(r'\s*', line).group(0) == indent and \
        not re.match(r'[-*] ', line.strip())


def vimhelp(text):
    lines = text.split('\n')
    code = False
    i = 0
    while i < len(lines):
        line = lines[i]
        if code:
            if line.startswith('<') or (line and not line[0].isspace()):
                code = False
            else:
                i += 1
                continue
        starts_code = bool(re.search(r'(^|\s)>[a-z]*$', line))
        if i == 0 or line.startswith('<'):
            code = starts_code
            i += 1
            continue
        m = HEADING.match(line)
        if m and '\t' not in m.group(0):
            # Right-align the tags to column 78 by display width, also where
            # nothing was spaced: vimdoc-language-server counts a Japanese
            # character as one column and leaves such headings misaligned.
            head = space(m.group(1), HELP_TOKEN)
            tags = m.group(2).strip()
            pad = WIDTH - width(head) - width(tags)
            lines[i] = head + ' ' * max(pad, 2) + tags
        elif m:
            pass
        else:
            new = space(line, HELP_TOKEN)
            if new != line and width(new) > WIDTH and '\t' not in new.lstrip('\t') \
                    and not starts_code:
                cut = break_at(new)
                if cut is not None:
                    head, tail = new[:cut].rstrip(), new[cut:].lstrip(' ')
                    indent = re.match(r'\s*', new).group(0)
                    lines[i] = head
                    nxt = lines[i + 1] if i + 1 < len(lines) else ''
                    if continues(new, nxt) and not re.search(r'(^|\s)>[a-z]*$', tail):
                        body = nxt.lstrip()
                        lines[i + 1] = indent + tail + joiner(tail, body) + body
                    else:
                        lines.insert(i + 1, indent + tail)
                    new = head
            lines[i] = new
        code = starts_code
        i += 1
    return '\n'.join(lines)


def main(args):
    check = '--check' in args
    files = [a for a in args if a != '--check']
    changed = []
    for path in files:
        with open(path, encoding='utf-8') as f:
            text = f.read()
        new = markdown(text) if path.endswith('.md') else vimhelp(text)
        if new != text:
            changed.append(path)
            if not check:
                with open(path, 'w', encoding='utf-8') as f:
                    f.write(new)
        if path.endswith(('.jax', '.txt')):
            for n, line in enumerate(new.split('\n'), 1):
                if width(line) > WIDTH:
                    print(f'{path}:{n}: over {WIDTH} columns', file=sys.stderr)
    for path in changed:
        print(path)
    return 1 if check and changed else 0


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))

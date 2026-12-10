#!/usr/bin/env python3
"""Record and cut the demo of goda-filer.vim (README).

Each section is its own VHS tape (generated here): its state is set up
while hidden, then the take runs. The takes are joined with a full-screen
card before each, fades, and subtitles under the picture, once in English
and once in Japanese:

    ./director.py               record every section, then cut both films
    ./director.py rec 3 5       record only sections 3 and 5
    ./director.py cut           cut again from the takes recorded already

Output: out/goda-filer-demo.{en,ja}.{mp4,gif}. See README.md for the
prerequisites.

The subtitles are timed from the tape itself: the script knows how long
each Type and Sleep takes, and stretches that timeline to the length of
the take VHS wrote.
"""

import json
import os
import shutil
import subprocess
import sys
from dataclasses import dataclass, field
from pathlib import Path

DEMO = Path(__file__).resolve().parent
OUT = DEMO / 'out'
WORK = DEMO / '.runtime' / 'cut'
PROJECT = '/tmp/starling'
# The project as the filer names it: /tmp is a link on macOS.
PROJECT_REAL = os.path.realpath('/tmp') + '/starling'
RUNTIME = DEMO / '.runtime'
FONTS = RUNTIME / 'fonts'
CLOUD = '/tmp/goda-demo/cloud'

W, H = 1280, 720       # the terminal
BAND = 110             # the subtitle band under it
FPS = 30
KEY_DELAY = 0.06       # VHS TypingSpeed: the wait after each key
BG = '#1a1b26'         # TokyoNight night
BAND_BG = BG
VIM = os.environ.get('DEMO_VIM', str(RUNTIME / 'vim/bin/vim'))

# --------------------------------------------------------------------------
# The script language of a take

@dataclass
class Take:
    """Commands of one VHS take and their expected timeline."""
    cmds: list = field(default_factory=list)
    t: float = 0.0
    subs: list = field(default_factory=list)  # (time, en, ja)

    def raw(self, cmd, secs):
        self.cmds.append(cmd)
        self.t += secs

    def wait(self, secs):
        if secs > 0:
            self.raw(f'Sleep {int(secs * 1000)}ms', secs)

    def type(self, text, ms):
        q = text.replace('\\', '\\\\').replace('"', '\\"')
        self.raw(f'Type@{ms}ms "{q}"', len(text) * ms / 1000)

    def key(self, name, n=1):
        for _ in range(n):
            self.raw(name, KEY_DELAY)

    def sub(self, en, ja):
        self.subs.append((self.t, en, ja))

    def nosub(self):
        self.subs.append((self.t, None, None))

    # -- rhythm helpers ------------------------------------------------

    def quick(self, text, after=0.35):
        """Text that does not matter: typed at once, then a breath."""
        self.type(text, 1)
        self.wait(after)

    def jump(self, pattern, after=0.3):
        """Move the cursor with a search: not the point, so quick."""
        self.quick('/' + pattern, 0.12)
        self.key('Enter')
        self.wait(after)

    def press(self, keys, before=0.45, after=1.0, ms=140):
        """Normal-mode keys that are the point: a breath before, slow
        keys, time to see what they did."""
        self.wait(before)
        self.type(keys, ms)
        self.wait(after)

    def write(self, text, ms=75, after=0.5):
        """Text the viewer should read as it is typed."""
        self.type(text, ms)
        self.wait(after)

    def ex(self, cmd, before=0.5, ms=70, after=1.4, quick=False):
        """An Ex command: quick when it is only a way there."""
        self.wait(before)
        self.type(':' + cmd, 1 if quick else ms)
        self.wait(0.35)
        self.key('Enter')
        self.wait(after)


@dataclass
class Section:
    num: str
    card: dict        # lang -> (title, description)
    start: str        # how the take starts (hidden): 'shell', 'nvim', 'vim'
    open: str = ''    # the spec nvim opens with
    prelude: callable = None  # hidden keys run before the take
    take: callable = None


def setup_shell(t, sec):
    t.raw('Hide', 0)
    t.raw(f'Type "sh {DEMO}/setup-project.sh {PROJECT} {CLOUD} >/dev/null 2>&1; '
          f"cd {PROJECT}; alias vim='{VIM} -u {DEMO}/vim/vimrc'; "
          f"PS1='\\[\\e[38;2;122;162;247m\\]starling\\[\\e[0m\\] $ '; clear\"", 0)
    t.raw('Enter', 0)
    t.raw('Sleep 1500ms', 0)
    if sec.start == 'nvim':
        t.raw(f"Type \"nvim +'e goda-filer:///{sec.open}'\"", 0)
        t.raw('Enter', 0)
        t.raw('Sleep 3500ms', 0)
        if sec.prelude:
            hidden = Take()
            sec.prelude(hidden)
            t.cmds += hidden.cmds
            t.raw('Sleep 1s', 0)
        t.raw('Type ":DemoClear"', 0)
        t.raw('Enter', 0)
        t.raw('Sleep 2500ms', 0)  # showkeys lets the keys go
    t.raw('Show', 0)


# --------------------------------------------------------------------------
# The sections

def s1(t):
    t.wait(0.8)
    t.write('nvim .', ms=110, after=0.4)
    t.key('Enter')
    t.wait(1.0)
    t.sub('A directory opens as a buffer. Git status follows each name.',
          'ディレクトリはバッファとして開く。名前の後ろには Git の状態')
    t.wait(2.2)
    t.sub('zo opens a directory in place', 'zo でその場に開く')
    t.press('jjj', before=0.3, after=0.3, ms=110)
    t.press('zo', after=1.2)
    t.sub('zO opens everything below it', 'zO で下まで全部開く')
    t.press('zO', after=1.3)
    t.sub('zc closes it again', 'zc でまた閉じる')
    t.press('zc', after=1.0)
    t.sub('zR opens the whole tree, zM closes it', 'zR で木の全部を開き、zM で全部閉じる')
    t.press('zR', after=1.6)
    t.press('zM', after=1.1)
    t.sub('<CR> enters a directory, - goes back up', '<CR> で中に入り、- で親に戻る')
    t.jump('docs')
    t.wait(0.3)
    t.key('Enter')
    t.wait(1.4)
    t.press('-', after=1.4)
    t.sub('g. shows hidden files', 'g. で隠しファイルも見せる')
    t.press('g.', after=1.6)
    t.press('g.', after=0.8)
    t.sub('<CR> on a file opens it in the same window', 'ファイルの上の <CR> は、同じ窓でそのファイルを開く')
    t.jump('README')
    t.key('Enter')
    t.wait(1.6)
    t.sub('Ctrl-O comes back', 'Ctrl-O で戻る')
    t.wait(0.4)
    t.key('Ctrl+O')
    t.wait(1.6)
    t.nosub()
    t.wait(0.4)


def s2_edits(t, show=True):
    """The edits of section 2 (also replayed, hidden, before section 3)."""
    sub = t.sub if show else (lambda *a: None)
    press = t.press if show else (lambda k, **kw: t.quick(k, 0.1))
    write = t.write if show else (lambda k, **kw: t.quick(k, 0.1))
    ex = t.ex if show else (lambda c, **kw: t.ex(c, before=0, after=0.3, quick=True))

    sub('Rename many at once with :s', 'まとめての名前の変更は :s で')
    t.jump('docs')
    press('zo', after=0.6)
    press('jVjj', ms=110, after=0.3)
    ex('s/txt/md/', after=1.6)
    sub('…or change the word', '1つなら単語を書き換えるだけ')
    t.jump('design')
    press('ciw', after=0.2)
    write('architecture', after=0.2)
    t.key('Escape')
    t.wait(1.3 if show else 0.1)
    sub('A new line creates a file, and the directories on its way',
        '行を足せばファイルができる。途中のディレクトリも')
    t.jump('internal')
    press('zo', after=0.5)
    press('o', after=0.2)
    write('cli/flags.go', after=0.2)
    t.key('Escape')
    t.wait(1.6 if show else 0.1)
    sub('dd and p move', 'dd と p で移動')
    t.jump('CHANGELOG')
    press('dd', after=0.6)
    t.jump('docs')
    press('p', after=1.4)
    sub('yy and p copy', 'yy と p でコピー')
    t.jump('README')
    press('yyp', after=0.4)
    t.quick('0f.i', 0.1)
    write('.ja', after=0.1)
    t.key('Escape')
    t.wait(1.4 if show else 0.1)
    sub('dd deletes. The save will put it in the trash.', 'dd で削除。保存のときにゴミ箱へ')
    t.jump('dist')
    press('dd', after=1.4)
    sub('The color of a line tells what the save will do', '行の色が、保存のときの操作を表す')
    t.wait(2.4 if show else 0)


def s2(t):
    t.sub('Nothing touches the disk until :w', ':w で保存するまで、ディスクは何も変わらない')
    t.wait(2.2)
    s2_edits(t)
    t.nosub()
    t.wait(0.3)


def s3(t):
    t.sub('Give two files the same name…', '2つのファイルに同じ名前を付けると…')
    t.jump('roadmap')
    t.press('ciw', after=0.2)
    t.write('architecture', after=0.2)
    t.key('Escape')
    t.wait(1.0)
    t.sub('…and the built-in language server flags it as you type',
          '…組み込みの言語サーバーが、打つそばから知らせる')
    t.wait(2.6)
    t.sub('u takes it back', 'u で戻す')
    t.press('u', after=1.2)
    t.sub(':w first shows every change as one plan', ':w は、まずすべての変更を1つの計画として見せる')
    t.ex('w', before=0.6, ms=160, after=3.6)
    t.sub('y carries it out', 'y で実行')
    t.press('y', before=0.6, after=2.2)
    t.nosub()
    t.wait(0.3)


def s4(t):
    t.sub('Open a remote beside the local folder', 'ローカルのフォルダの隣に、リモートを開く')
    t.wait(0.8)
    t.type(':vsplit ', 1)
    t.wait(0.3)
    t.write('goda-filer:///rclone:cloud:', ms=55, after=0.3)
    t.key('Enter')
    t.wait(1.2)
    t.sub('cloud: is an rclone remote (in this demo, an alias of a local folder)',
          'cloud: は rclone のリモート (このデモではローカルのフォルダのエイリアス)')
    t.wait(2.6)
    t.sub('yy here, p there: a copy to the remote', 'こちらで yy、あちらで p。リモートへのコピー')
    t.key('Ctrl+W')
    t.quick('h', 0.2)
    t.jump('dist')
    t.press('zo', after=0.4)
    t.press('jyy', after=0.6, ms=110)
    t.key('Ctrl+W')
    t.quick('l', 0.2)
    t.jump('releases')
    t.press('zo', after=0.4)
    t.press('p', after=1.4)
    t.sub('dd there, p here: a move back', 'あちらで dd、こちらで p。手元への移動')
    t.jump('inbox')
    t.press('zo', after=0.4)
    t.press('jdd', after=0.6, ms=110)
    t.key('Ctrl+W')
    t.quick('h', 0.2)
    t.jump('docs')
    t.press('zo', after=0.4)
    t.press('p', after=1.4)
    t.sub('One :w saves both sides', '1回の :w で両側を保存')
    t.ex('w', ms=160, after=3.0)
    t.press('y', after=1.8)
    t.sub('A .zip opens as a folder, read-only (rclone’s archive backend)',
          '.zip もフォルダとして開く。読むだけ (rclone の archive)')
    t.jump('zip')
    t.wait(0.3)
    t.key('Enter')
    t.wait(1.2)
    t.press('zR', after=2.4)
    t.nosub()
    t.wait(0.3)


def s5(t):
    t.sub('gs switches to the Git change list (a key of the user’s config)',
          'gs で Git の変更の一覧へ (ユーザー設定のキー)')
    t.press('gs', before=0.8, after=2.4)
    t.sub('The two letters are git status --short: index, then work tree',
          '2文字は git status --short のもの。index、作業ツリーの順')
    t.wait(3.0)
    t.sub('Rewrite ?? to A. to stage the new files', '?? を A. に書き換えて、新しいファイルをステージ')
    t.ex('%s/??/A./', after=1.8)
    t.sub('<< stages one line: a small operator in the user’s config',
          '<< で1行ステージ。ユーザー設定の小さなオペレータ')
    t.press('G', after=0.4)
    t.press('<<', after=1.6)
    t.sub('Completion tells what each choice does', '補完が、それぞれの文字で何が起きるかを教える')
    t.press('7G', after=0.4)
    t.press('ciW', after=0.3)
    t.key('Ctrl+X')
    t.key('Ctrl+O')
    t.wait(3.2)
    t.key('Ctrl+N')
    t.wait(0.9)
    t.key('Ctrl+Y')
    t.key('Escape')
    t.wait(1.0)
    t.sub('Discarding cannot be undone, so it is always confirmed',
          '変更を捨てるのは取り消せないので、必ず確認が出る')
    t.ex('w', ms=160, after=3.4)
    t.press('y', after=2.2)
    t.nosub()
    t.wait(0.3)


def s6(t):
    t.wait(0.6)
    t.quick(':e ', 0.15)
    t.write('goda-filer:///gitlog:/tmp/starling', ms=40, after=0.3)
    t.key('Enter')
    t.wait(1.2)
    t.sub('gitlog: one commit a line, newest first', 'gitlog: は1行に1コミット、新しい順')
    t.wait(2.4)
    t.sub('zo shows the files a commit changed', 'zo で、そのコミットが変えたファイル')
    t.jump('Add S3')
    t.press('zo', after=1.6)
    t.sub('K shows its git show', 'K で git show')
    t.press('K', after=3.0)
    t.sub('<CR> opens the whole tree of that commit', '<CR> で、そのコミットのツリー全体へ')
    t.press('zc', after=0.2)
    t.wait(0.3)
    t.key('Enter')
    t.wait(1.0)
    t.press('zR', after=1.8)
    t.sub('gs narrows it to what changed', 'gs で、変わったファイルだけに')
    t.press('gs', after=0.8)
    t.press('zR', after=1.6)
    t.sub('Files read as they were then', 'ファイルはその時点の中身で開く')
    t.jump('s3')
    t.key('Enter')
    t.wait(2.4)
    t.key('Ctrl+O')
    t.wait(0.8)
    t.sub('- goes back to the log', '- で一覧へ戻る')
    t.press('-', after=1.8)
    t.nosub()
    t.wait(0.3)


def s7(t):
    t.sub('A typo in a message? Edit the line', 'メッセージの誤字は、行を直すだけ')
    t.jump('tpyo')
    t.press('ciw', after=0.2)
    t.write('typo', ms=110, after=0.2)
    t.key('Escape')
    t.wait(1.4)
    t.sub('Put a commit under another, open, one to fix it up',
          '開いたコミットの下に別のコミットを置くと fixup')
    t.jump('Fix S3')
    t.press('dd', after=0.8)
    t.jump('Add S3')
    t.press('zo', after=0.6)
    t.press('p', after=1.8)
    t.sub('Delete a line to drop the commit', '行を消せば drop')
    t.press('gg', after=0.3)
    t.press('dd', after=1.4)
    t.sub(':w shows the rewrite before it happens', ':w で、書き換えの中身を先に見せる')
    t.ex('w', ms=160, after=4.0)
    t.sub('y rewrites the history. git reset --keep ORIG_HEAD undoes it.',
          'y で履歴を書き換え。git reset --keep ORIG_HEAD で戻せる')
    t.press('y', after=2.8)
    t.nosub()
    t.wait(0.3)


def s8(t):
    t.wait(0.8)
    t.write('vim .', ms=110, after=0.4)
    t.key('Enter')
    t.wait(1.8)
    t.sub('Vim 9.2 with +lua: the same filer, keys and icons',
          '+lua の Vim 9.2 でも、同じファイラ・キー・アイコン')
    t.wait(1.6)
    t.jump('docs')
    t.press('zo', after=0.6)
    t.press('j', after=0.2)
    t.press('ciw', after=0.2)
    t.write('usage', after=0.2)
    t.key('Escape')
    t.sub('The language server through coc.nvim: a clash shows at once',
          '言語サーバーは coc.nvim でつなぐ。名前がぶつかればすぐ分かる')
    t.wait(3.0)
    t.press('u', after=1.0)
    t.nosub()
    t.press('gs', after=1.6)
    t.sub('The Git change list: K tells what the letters mean',
          'Git の変更の一覧。K で文字の意味が出る')
    t.quick('Gk', 0.2)  # CHANGELOG.md: its name is not text here, the label is
    t.press('K', after=2.2)
    t.sub('Completion offers the new letters, with what they do',
          '補完が、書ける文字とその意味を出す')
    t.press('c2l', after=0.3)
    t.write('A', after=1.8)
    t.key('Enter')
    t.key('Escape')
    t.wait(0.8)
    t.sub(':w, the plan in a popup, y: staged',
          ':w で計画がポップアップに出て、y でステージ')
    t.ex('w', ms=160, after=2.6)
    t.press('y', after=2.0)
    t.nosub()
    t.wait(0.3)


SECTIONS = [
    Section('01', {'en': ('A directory is a buffer', 'Open and close the tree with Vim’s fold keys'),
                   'ja': ('ディレクトリはバッファ', '木の開閉は、Vim の折りたたみのキーで')},
            'shell', take=s1),
    Section('02', {'en': ('Edit the listing', 'Rename, create, move, copy and delete with plain Vim'),
                   'ja': ('一覧を編集する', '名前の変更・作成・移動・コピー・削除を、ふつうの Vim の操作で')},
            'nvim', open=f'local:{PROJECT_REAL}', take=s2),
    Section('03', {'en': ('Check, then save', 'Mistakes show as you type. :w shows the plan first.'),
                   'ja': ('確かめてから保存', '間違いは打つそばから分かり、:w はまず計画を見せる')},
            'nvim', open=f'local:{PROJECT_REAL}', prelude=lambda t: s2_edits(t, show=False), take=s3),
    Section('04', {'en': ('Any storage, the same edits', 'Remotes rclone reaches (S3, Google Drive, SFTP…) and .zip files'),
                   'ja': ('どこでも同じ編集', 'rclone が届くリモート (S3・Google Drive・SFTP…) も、.zip も')},
            'nvim', open=f'local:{PROJECT_REAL}', take=s4),
    Section('05', {'en': ('Stage by editing letters', 'gitstatus: lists the changes. Rewrite the status, then :w.'),
                   'ja': ('文字を書き換えてステージ', 'gitstatus: は変更の一覧。状態の文字を書き換えて :w')},
            'nvim', open=f'local:{PROJECT_REAL}', take=s5),
    Section('06', {'en': ('History is a tree too', 'Browse commits, their changes and their files'),
                   'ja': ('履歴もツリー', 'コミットと、その変更と、そのときのファイルを見て回る')},
            'nvim', open=f'local:{PROJECT_REAL}', take=s6),
    Section('07', {'en': ('Rewrite history like a list', 'Reword, fix up and drop by editing lines'),
                   'ja': ('リストのように履歴を書き換える', '行を編集して、reword・fixup・drop')},
            'nvim', open=f'gitlog:{PROJECT}', take=s7),
    Section('08', {'en': ('Vim too', 'The same filer in Vim 9.2 with +lua, the language server through coc.nvim'),
                   'ja': ('Vim でも', '+lua の Vim 9.2 でも同じファイラ。言語サーバーは coc.nvim で')},
            'shell', take=s8),
]

TITLE = {'en': ('goda-filer.vim', 'A filer you edit like text, for Neovim and Vim'),
         'ja': ('goda-filer.vim', 'テキストのように編集するファイラ。Neovim と Vim で')}
END = {'en': ('goda-filer.vim', 'Edit the text, then :w', 'github.com/gw31415/goda-filer.vim',
              'Neovim 0.11+  ·  Vim 9.2+ with +lua'),
       'ja': ('goda-filer.vim', 'テキストを編集して、:w', 'github.com/gw31415/goda-filer.vim',
              'Neovim 0.11 以降  ·  +lua の Vim 9.2 以降')}

# --------------------------------------------------------------------------
# Recording

# TokyoNight night, with the background Neovim draws (#1a1b26) so the
# terminal, its padding, the subtitle band and the cards are one surface.
THEME = json.dumps({
    'name': 'TokyoNight Night', 'background': BG, 'foreground': '#c0caf5',
    'cursor': '#c0caf5', 'selection': '#283457',
    'black': '#15161e', 'red': '#f7768e', 'green': '#9ece6a', 'yellow': '#e0af68',
    'blue': '#7aa2f7', 'magenta': '#bb9af7', 'cyan': '#7dcfff', 'white': '#a9b1d6',
    'brightBlack': '#414868', 'brightRed': '#f7768e', 'brightGreen': '#9ece6a',
    'brightYellow': '#e0af68', 'brightBlue': '#7aa2f7', 'brightMagenta': '#bb9af7',
    'brightCyan': '#7dcfff', 'brightWhite': '#c0caf5'})

TAPE_HEAD = f'''Set Width {W}
Set Height {H}
Set FontSize 18
Set FontFamily "HackGen Console NF"
Set LineHeight 1.15
Set Padding 18
Set Framerate {FPS}
Set TypingSpeed {int(KEY_DELAY * 1000)}ms
Set Theme {THEME}
Set Shell bash
'''


def tape_of(sec):
    t = Take()
    setup_shell(t, sec)
    start = len(t.cmds)
    sec.take(t)
    return t, start


def record(sec):
    WORK.mkdir(parents=True, exist_ok=True)
    t, _ = tape_of(sec)
    clip = WORK / f'clip{sec.num}.mp4'
    tape = WORK / f'clip{sec.num}.tape'
    tape.write_text(f'Output "{clip}"\n' + TAPE_HEAD + '\n'.join(t.cmds) + '\n')
    print(f'== recording section {sec.num} ({t.t:.1f}s expected)', flush=True)
    subprocess.run(['vhs', '-q', str(tape)], check=True, cwd=DEMO)
    (WORK / f'clip{sec.num}.json').write_text(json.dumps({'expected': t.t, 'subs': t.subs}))


def env():
    e = dict(os.environ)
    e.update({
        'XDG_CONFIG_HOME': str(DEMO),
        # The programs and fonts of deps.toml (./fetch.py) come first.
        'PATH': os.pathsep.join([str(RUNTIME / 'bin'), e.get('PATH', '')]),
        'FONTCONFIG_FILE': str(RUNTIME / 'fonts.conf'),
        'XDG_DATA_HOME': str(DEMO / '.runtime/data'),
        'XDG_STATE_HOME': str(DEMO / '.runtime/state'),
        'XDG_CACHE_HOME': str(DEMO / '.runtime/cache'),
        'RCLONE_CONFIG': str(DEMO / 'rclone.conf'),
        'MISE_DATA_DIR': e.get('MISE_DATA_DIR', str(Path.home() / '.local/share/mise')),
        'MISE_STATE_DIR': e.get('MISE_STATE_DIR', str(Path.home() / '.local/state/mise')),
        'GIT_TERMINAL_PROMPT': '0',
    })
    if hasattr(os, 'geteuid') and os.geteuid() == 0:
        e['VHS_NO_SANDBOX'] = 'true'  # VHS's Chromium refuses root otherwise
    return e


# --------------------------------------------------------------------------
# Cutting

# (bold, light) of the cards; the subtitles take the first in English and
# SUB_JA in Japanese. All of them in deps.toml.
FONT = {'en': ('Inter', 'Inter Light'), 'ja': ('Noto Sans JP', 'Noto Sans JP Light')}
SUB_JA = 'Noto Sans JP'


def ass_color(hexrgb, alpha=0):
    r, g, b = hexrgb[1:3], hexrgb[3:5], hexrgb[5:7]
    return f'&H{alpha:02X}{b}{g}{r}'.upper()


def ass_time(s):
    s = max(s, 0)
    h, s = divmod(s, 3600)
    m, s = divmod(s, 60)
    return f'{int(h)}:{int(m):02d}:{s:05.2f}'


def ass_esc(text):
    return text.replace('{', '(').replace('}', ')').replace('\n', '\\N')


def ass_doc(styles, events):
    head = f'''[Script Info]
ScriptType: v4.00+
PlayResX: {W}
PlayResY: {H + BAND}
WrapStyle: 2
ScaledBorderAndShadow: yes

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
'''
    body = '\n'.join(
        f'Style: {n},{f},{size},{ass_color(c)},&H00000000,&H00000000,&H00000000,{-1 if bold else 0},0,0,0,100,100,{sp},0,1,0,0,{al},60,60,{mv},1'
        for n, f, size, c, bold, sp, al, mv in styles)
    ev = '\n'.join(f'Dialogue: 0,{ass_time(a)},{ass_time(b)},{st},,0,0,0,,{txt}' for a, b, st, txt in events)
    return head + body + '\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n' + ev + '\n'


def card_ass(lang, kind, data, dur):
    bold, light = FONT[lang]
    x = 150
    if kind == 'section':
        num, (title, desc) = data
        styles = [('Num', bold, 30, '#7aa2f7', True, 2, 7, 0),
                  ('Title', bold, 66 if lang == 'en' else 60, '#c0caf5', True, 0, 7, 0),
                  ('Desc', light, 30 if lang == 'en' else 28, '#9aa5ce', False, 0, 7, 0)]
        mid = (H + BAND) // 2
        ev = [(0, dur, 'Num', f'{{\\pos({x},{mid - 120})}}{num}'),
              (0, dur, 'Title', f'{{\\pos({x},{mid - 70})}}{ass_esc(title)}'),
              (0, dur, 'Desc', f'{{\\pos({x},{mid + 30})}}{ass_esc(desc)}')]
    else:
        lines = data
        styles = [('Title', bold, 76, '#c0caf5', True, 0, 5, 0),
                  ('Sub', light, 32 if lang == 'en' else 30, '#9aa5ce', False, 0, 5, 0),
                  ('Link', bold, 28, '#7aa2f7', False, 0, 5, 0)]
        cx, mid = W // 2, (H + BAND) // 2
        ev = [(0, dur, 'Title', f'{{\\pos({cx},{mid - 40})}}{ass_esc(lines[0])}'),
              (0, dur, 'Sub', f'{{\\pos({cx},{mid + 40})}}{ass_esc(lines[1])}')]
        if len(lines) > 2:
            ev += [(0, dur, 'Link', f'{{\\pos({cx},{mid + 110})}}{ass_esc(lines[2])}')]
        if len(lines) > 3:
            ev += [(0, dur, 'Sub', f'{{\\pos({cx},{mid + 160})\\fs24}}{ass_esc(lines[3])}')]
    return ass_doc(styles, ev)


def subs_ass(lang, subs, scale, dur):
    font = FONT[lang][0] if lang == 'en' else SUB_JA
    size = 30 if lang == 'en' else 29
    mv = (BAND - size) // 2 - 2
    styles = [('Sub', font, size, '#d5d9f0', lang == 'en', 0, 2, mv)]
    ev = []
    for i, (t, en, ja) in enumerate(subs):
        text = en if lang == 'en' else ja
        if not text:
            continue
        end = subs[i + 1][0] if i + 1 < len(subs) else dur / scale
        ev.append((t * scale, min(end * scale, dur), 'Sub', '{\\fad(150,120)}' + ass_esc(text)))
    return ass_doc(styles, ev)


def ff(*args):
    subprocess.run(['ffmpeg', '-hide_banner', '-loglevel', 'error', '-y', *args], check=True)


def duration(path):
    out = subprocess.run(['ffprobe', '-v', 'error', '-show_entries', 'format=duration', '-of', 'csv=p=0', str(path)],
                         capture_output=True, text=True, check=True).stdout
    return float(out)


ENC = ['-c:v', 'libx264', '-preset', 'slow', '-crf', '16', '-pix_fmt', 'yuv420p', '-r', str(FPS)]


def render_card(lang, name, kind, data, dur=3.4):
    ass = WORK / f'{name}.{lang}.ass'
    ass.write_text(card_ass(lang, kind, data, dur))
    out = WORK / f'{name}.{lang}.mp4'
    ff('-f', 'lavfi', '-i', f'color=c={BG}:s={W}x{H + BAND}:d={dur}:r={FPS}',
       '-vf', f"ass='{ass}':fontsdir='{FONTS}',fade=in:st=0:d=0.6,fade=out:st={dur - 0.45}:d=0.45", *ENC, str(out))
    return out


def render_clip(lang, sec):
    clip = WORK / f'clip{sec.num}.mp4'
    meta = json.loads((WORK / f'clip{sec.num}.json').read_text())
    dur = duration(clip)
    scale = dur / meta['expected']
    ass = WORK / f'clip{sec.num}.{lang}.ass'
    ass.write_text(subs_ass(lang, meta['subs'], scale, dur))
    out = WORK / f'seg{sec.num}.{lang}.mp4'
    ff('-i', str(clip), '-vf',
       f"pad={W}:{H + BAND}:0:0:color={BAND_BG},ass='{ass}':fontsdir='{FONTS}',"
       f"fade=in:st=0:d=0.6,fade=out:st={dur - 0.4}:d=0.4", *ENC, str(out))
    print(f'   section {sec.num}: {dur:.1f}s (timeline x{scale:.3f})')
    return out


def cut(lang):
    print(f'== cutting ({lang})', flush=True)
    segs = [render_card(lang, 'title', 'title', TITLE[lang], 3.6)]
    for sec in SECTIONS:
        if not (WORK / f'clip{sec.num}.mp4').exists():
            print(f'   section {sec.num}: no take, skipped')
            continue
        segs.append(render_card(lang, f'card{sec.num}', 'section', (sec.num, sec.card[lang])))
        segs.append(render_clip(lang, sec))
    segs.append(render_card(lang, 'end', 'title', END[lang], 4.6))
    lst = WORK / f'concat.{lang}.txt'
    lst.write_text(''.join(f"file '{s}'\n" for s in segs))
    OUT.mkdir(exist_ok=True)
    mp4 = OUT / f'goda-filer-demo.{lang}.mp4'
    ff('-f', 'concat', '-safe', '0', '-i', str(lst), '-c', 'copy', '-movflags', '+faststart', str(mp4))
    gif = OUT / f'goda-filer-demo.{lang}.gif'
    gw = int(os.environ.get('DEMO_GIF_WIDTH', '1000'))
    fps = os.environ.get('DEMO_GIF_FPS', '12')
    ff('-i', str(mp4), '-vf',
       f'fps={fps},scale={gw}:-1:flags=lanczos,split[a][b];'
       '[a]palettegen=max_colors=96:stats_mode=diff[p];'
       '[b][p]paletteuse=dither=none:diff_mode=rectangle', str(gif))
    print(f'   wrote {mp4} ({duration(mp4):.0f}s), {gif} ({gif.stat().st_size / 1e6:.1f} MB)')


def main(argv):
    os.environ.update(env())
    cmd = argv[0] if argv else 'all'
    if cmd in ('all', 'rec'):
        for tool in ('vhs', 'nvim', 'go', 'git', 'ffmpeg', 'zip'):
            if not shutil.which(tool):
                sys.exit(f'missing prerequisite: {tool} (./fetch.py, or see README.md)')
        subprocess.run(['nvim', '--headless', '-c', 'call goda_filer#build()', '-c', 'qa'],
                       check=True, stdin=subprocess.DEVNULL)
        # Vim keeps its own binary (in its cache): built here too, not in a take.
        subprocess.run([VIM, '-Nu', str(DEMO / 'vim/vimrc'), '-es', '-c', 'call goda_filer#build()', '-c', 'qa!'],
                       check=True, stdin=subprocess.DEVNULL)
        only = set(argv[1:]) if cmd == 'rec' else set()
        for sec in SECTIONS:
            if not only or sec.num.lstrip('0') in {o.lstrip('0') for o in only}:
                record(sec)
    if cmd in ('all', 'cut'):
        langs = argv[1:] if cmd == 'cut' and len(argv) > 1 else ['en', 'ja']
        for lang in langs:
            cut(lang)


if __name__ == '__main__':
    main(sys.argv[1:])

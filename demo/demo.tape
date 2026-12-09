# The demo of goda-filer.vim (README). Run ./record.sh, not vhs directly:
# it resets the project (/tmp/starling) and the S3 folder first.
#
# Scenes (the caption in the statusline names each):
#   1 rename many files with :s
#   2 create, move and copy with o, dd/p, yy/p
#   3 an impossible edit shows up before saving; :w shows the whole plan
#   4 a second backend: copy a file to S3 (rclone) with yy/p
#   5 gitlog: reword a commit and drop one by editing lines
#   6 gitstatus: stage by rewriting the status letters (LSP completion)
# The HUD (demo/nvim/init.lua) shows the keys typed on the right.

Output "goda-filer-demo.gif"
Output "goda-filer-demo.mp4"
Set Width 1280
Set Height 760
Set FontSize 17
Set FontFamily "HackGen Console NF"
Set LineHeight 1.15
Set Padding 16
Set TypingSpeed 65ms
Set Theme "TokyoNight"
Set Shell bash

Hide
Type "export PS1='\[\e[34m\]starling\[\e[0m\] $ '; cd /tmp/starling; clear"
Enter
Sleep 500ms
Show

# --- open --------------------------------------------------------------
Sleep 600ms
Type "nvim ."
Sleep 400ms
Enter
Sleep 1.6s
Hide
Type ":Caption A directory is a buffer. Edit the text, then :w"
Enter
Show
Sleep 1s
Type "zR"
Sleep 2.2s

# --- 1 rename ----------------------------------------------------------
Hide
Type@10ms ":Caption 1/6 Rename many files with one :s"
Enter
Show
Sleep 800ms
Type "/design"
Enter
Sleep 400ms
Type "Vjj"
Sleep 600ms
Type ":s/txt/md/"
Sleep 400ms
Enter
Sleep 1.6s

# --- 2 create, move, copy ----------------------------------------------
Hide
Type@10ms ":Caption 2/6 Add a line to create · dd p to move · yy p to copy"
Enter
Show
Sleep 800ms
Type "/internal"
Enter
Sleep 300ms
Type "o"
Sleep 500ms
Type "cli/flags.go"
Escape
Sleep 1s
Type "/CHANGE"
Enter
Sleep 300ms
Type "dd"
Sleep 600ms
Type "/docs\/"
Enter
Sleep 300ms
Type "p"
Sleep 1s
Type "/README"
Enter
Sleep 300ms
Type "yyp"
Sleep 400ms
Type "0f.i.ja"
Escape
Sleep 1.4s

# --- 3 diagnostics, then the plan --------------------------------------
Hide
Type@10ms ":Caption 3/6 Mistakes show up before you save"
Enter
Show
Sleep 800ms
Type "/usage"
Enter
Sleep 300ms
Type "ciwdesign"
Escape
Sleep 2.6s
Type "u"
Sleep 900ms
Hide
Type@10ms ":Caption 3/6 :w shows the whole plan. y applies it"
Enter
Show
Sleep 600ms
Type ":w"
Sleep 300ms
Enter
Sleep 3.2s
Type "y"
Sleep 1.6s

# --- 4 S3 --------------------------------------------------------------
Hide
Type@10ms ":Caption 4/6 Same edits on any backend: copy a file to S3 (rclone)"
Enter
Show
Sleep 800ms
Type "/tar.gz"
Enter
Sleep 300ms
Type "yy"
Sleep 500ms
Type@35ms ":vsplit goda-filer://rclone:s3:goda-filer-demo/releases"
Sleep 300ms
Enter
Sleep 3s
Type "p"
Sleep 800ms
Type ":w"
Enter
Sleep 2.4s
Type "y"
Sleep 2.6s

# --- 5 gitlog ----------------------------------------------------------
Hide
Type ":only"
Enter
Type@10ms ":Caption 5/6 gitlog: rewrite Git history by editing lines"
Enter
Show
Sleep 600ms
Type@35ms ":e goda-filer://gitlog:/tmp/starling"
Sleep 300ms
Enter
Sleep 2s
Type "/S3"
Enter
Sleep 300ms
Type "zO"
Sleep 1.6s
Type "/tpyo"
Enter
Sleep 300ms
Type "ciwtypo"
Escape
Sleep 900ms
Type "gg"
Sleep 300ms
Type "dd"
Sleep 1.2s
Type ":w"
Enter
Sleep 3.2s
Type "y"
Sleep 2.6s

# --- 6 gitstatus -------------------------------------------------------
Hide
Type@10ms ":Caption 6/6 gitstatus: stage by editing the status letters"
Enter
Show
Sleep 600ms
Type@35ms ":e goda-filer://gitstatus:/tmp/starling"
Sleep 300ms
Enter
Sleep 2.2s
Type ":%s/??/A./"
Sleep 300ms
Enter
Sleep 1.4s
Type "G$ciW"
Sleep 600ms
Ctrl+X
Ctrl+O
Sleep 2.6s
Ctrl+Y
Escape
Sleep 800ms
Type ":w"
Enter
Sleep 2.6s
Type "y"
Sleep 2s

# --- end ---------------------------------------------------------------
Hide
Type ":DemoEnd"
Enter
Show
Sleep 4.5s

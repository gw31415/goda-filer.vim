#!/usr/bin/env python3
"""Put in place what deps.toml pins: the plugins (plugins/), the programs
(.runtime/bin), Vim with +lua (.runtime/vim) and the fonts
(.runtime/fonts). Run it again after changing deps.toml: what already
matches is left alone.

    ./fetch.py            everything
    ./fetch.py plugins    one part: plugins, tools, vim or fonts
"""

import fnmatch
import io
import os
import platform
import shutil
import subprocess
import sys
import tarfile
import tomllib
import urllib.request
import zipfile
from pathlib import Path

DEMO = Path(__file__).resolve().parent
RUNTIME = DEMO / '.runtime'
PLUGINS = DEMO / 'plugins'
BIN = RUNTIME / 'bin'
FONTS = RUNTIME / 'fonts'
DEPS = tomllib.loads((DEMO / 'deps.toml').read_text())


def run(*cmd, **kw):
    subprocess.run(cmd, check=True, **kw)


def out(*cmd, **kw):
    return subprocess.run(cmd, check=True, capture_output=True, text=True, **kw).stdout.strip()


def platform_key():
    arch = platform.machine().lower()
    arch = {'amd64': 'x86_64', 'arm64': 'aarch64' if sys.platform != 'darwin' else 'arm64'}.get(arch, arch)
    return f'{sys.platform}-{arch}'


def download(url):
    print(f'   {url}', flush=True)
    with urllib.request.urlopen(url) as r:
        return r.read()


def members(data, url):
    """The files of an archive (or the one file at url): {path: bytes}."""
    if url.endswith('.zip'):
        z = zipfile.ZipFile(io.BytesIO(data))
        return {n: (lambda n=n: z.read(n)) for n in z.namelist() if not n.endswith('/')}
    if '.tar' in url[-8:] or url.endswith('.tgz'):
        t = tarfile.open(fileobj=io.BytesIO(data))
        return {m.name: (lambda m=m: t.extractfile(m).read()) for m in t.getmembers() if m.isfile()}
    return {url.rsplit('/', 1)[1]: lambda: data}


def plugins():
    PLUGINS.mkdir(exist_ok=True)
    self_link = PLUGINS / 'goda-filer.vim'
    if not self_link.is_symlink():
        self_link.symlink_to('../..')
    for name, p in DEPS['plugins'].items():
        d = PLUGINS / name
        if (d / '.git').exists() and out('git', '-C', str(d), 'rev-parse', 'HEAD') == p['rev']:
            continue
        print(f'== plugin {name} {p["rev"][:10]}', flush=True)
        if not (d / '.git').exists():
            run('git', 'init', '-q', str(d))
            run('git', '-C', str(d), 'remote', 'add', 'origin', p['repo'])
        run('git', '-C', str(d), 'fetch', '-q', '--depth', '1', 'origin', p['rev'])
        run('git', '-C', str(d), 'checkout', '-q', '--detach', 'FETCH_HEAD')


def tools():
    key = platform_key()
    BIN.mkdir(parents=True, exist_ok=True)
    for name, t in DEPS['tools'].items():
        dest = RUNTIME / 'tools' / name
        stamp = dest / '.version'
        url = t['url'].get(key)
        if url is None:
            if all(shutil.which(b) for b in t['bin']):
                print(f'== {name}: no build for {key} in deps.toml, using the one on PATH')
            else:
                sys.exit(f'{name}: no build for {key} in deps.toml; install it yourself (README.md)')
            continue
        url = url.format(version=t['version'])
        if not (stamp.exists() and stamp.read_text() == url):
            print(f'== {name} {t["version"]}', flush=True)
            shutil.rmtree(dest, ignore_errors=True)
            dest.mkdir(parents=True)
            data = download(url)
            if '.tar' in url[-8:]:
                # Keep the tree (Neovim and Node.js need their lib/ and
                # share/), with their links and modes.
                tarfile.open(fileobj=io.BytesIO(data)).extractall(dest, filter='tar')
            else:
                for path, read in members(data, url).items():
                    f = dest / path
                    f.parent.mkdir(parents=True, exist_ok=True)
                    f.write_bytes(read())
            stamp.write_text(url)
        for b, pattern in t['bin'].items():
            found = [p for p in dest.rglob('*') if fnmatch.fnmatch(str(p.relative_to(dest)), pattern)]
            if not found:
                sys.exit(f'{name}: {pattern} is not in {url}')
            found[0].chmod(0o755)
            link = BIN / b
            link.unlink(missing_ok=True)
            link.symlink_to(found[0])


def vim():
    v = DEPS['vim']
    dest = RUNTIME / 'vim'
    exe = dest / 'bin' / 'vim'
    stamp = dest / '.version'
    if exe.exists() and stamp.exists() and stamp.read_text() == v['tag']:
        return
    print(f'== vim {v["tag"]} (+lua), built from source', flush=True)
    src = RUNTIME / 'src' / 'vim'
    shutil.rmtree(src, ignore_errors=True)
    run('git', 'clone', '-q', '--depth', '1', '--branch', v['tag'], v['repo'], str(src))
    lua = ['--enable-luainterp=yes']
    luajit = shutil.which('luajit')
    if luajit:
        lua += ['--with-luajit', f'--with-lua-prefix={Path(luajit).resolve().parent.parent}']
    elif sys.platform == 'darwin' and shutil.which('brew'):
        lua += [f'--with-lua-prefix={out("brew", "--prefix", "lua")}']
    run('./configure', f'--prefix={dest}', '--with-features=huge', '--enable-gui=no',
        '--without-x', '--enable-fail-if-missing', *lua, cwd=src, stdout=subprocess.DEVNULL)
    run('make', f'-j{os.cpu_count() or 2}', cwd=src, stdout=subprocess.DEVNULL)
    run('make', 'install', cwd=src, stdout=subprocess.DEVNULL)
    if out(str(exe), '--version').find('+lua') < 0:
        sys.exit('vim: built without +lua (install the LuaJIT headers, see deps.toml)')
    stamp.write_text(v['tag'])


def fonts():
    FONTS.mkdir(parents=True, exist_ok=True)
    for name, f in DEPS['fonts'].items():
        want = [FONTS / Path(p).name.lstrip('*') for p in f['files']]
        if not all(w.exists() for w in want):
            print(f'== font {name}', flush=True)
            files = members(download(f['url']), f['url'])
            for pattern in f['files']:
                found = [p for p in files if fnmatch.fnmatch(p, pattern)]
                if not found:
                    sys.exit(f'font {name}: {pattern} is not in {f["url"]}')
                (FONTS / Path(found[0]).name).write_bytes(files[found[0]]())
    # fontconfig (Linux): the recording points FONTCONFIG_FILE here, so
    # the fonts need no installing.
    (RUNTIME / 'fonts.conf').write_text(
        '<?xml version="1.0"?>\n<!DOCTYPE fontconfig SYSTEM "urn:fontconfig:fonts.dtd">\n'
        '<fontconfig>\n  <include ignore_missing="yes">/etc/fonts/fonts.conf</include>\n'
        f'  <dir>{FONTS}</dir>\n  <cachedir>{RUNTIME / "fontcache"}</cachedir>\n</fontconfig>\n')
    if sys.platform == 'darwin':
        lib = Path.home() / 'Library' / 'Fonts'
        for f in FONTS.iterdir():
            if not (lib / f.name).exists():
                shutil.copy2(f, lib / f.name)


PARTS = {'plugins': plugins, 'tools': tools, 'vim': vim, 'fonts': fonts}

if __name__ == '__main__':
    for part in sys.argv[1:] or PARTS:
        if part not in PARTS:
            sys.exit(f'unknown part {part}: one of {", ".join(PARTS)}')
        PARTS[part]()

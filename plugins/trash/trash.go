// Package trash is the built-in plugin "trash" of goda-filer.vim, with the
// capability Trash: a delete of a local file (an entry of a backend with a
// local path, backend.Localizer) moves it to the trash of the user instead.
// Leave it out of the configuration module for deletes for good.
package trash

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/plugins"
	"github.com/gw31415/goda-filer.vim/plugins/local"
)

// New returns the trash: list it in godafiler.Options.Trashes.
func New() plugins.Trash {
	return plugins.TrashFunc{TakesFunc: takes, TrashFunc: trashEntry}
}

// Keeper is a backend whose entries can have a local path and still not go
// to the trash: NoTrash(p) is true when a delete of p is not a delete of its
// file (plugins/gitstatus: an unstage or a discard).
type Keeper interface {
	NoTrash(p string) bool
}

func takes(b backend.Backend, p string) bool {
	if k, ok := b.(Keeper); ok && k.NoTrash(p) {
		return false
	}
	_, ok := plugins.LocalPath(b, p)
	return ok
}

func trashEntry(ctx context.Context, b backend.Backend, p string) error {
	full, ok := plugins.LocalPath(b, p)
	if !ok {
		return fmt.Errorf("trash: %s is not a local file", p)
	}
	return trash(full)
}

// trash moves full to the trash of the user: ~/.Trash on macOS, the
// freedesktop.org trash ($XDG_DATA_HOME/Trash) elsewhere. A file on another
// file system than the trash is not moved (nor deleted): the error says so.
func trash(full string) error {
	if runtime.GOOS == "darwin" {
		return trashMac(full)
	}
	return trashXDG(full)
}

func trashMac(full string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".Trash")
	base := filepath.Base(full)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; i < 1000; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s %d%s", stem, i, ext)
		}
		err := local.RenameNoReplace(full, filepath.Join(dir, name))
		if errors.Is(err, fs.ErrExist) || errors.Is(err, syscall.EEXIST) {
			continue
		}
		return crossDevice(err, full)
	}
	return fmt.Errorf("trash: no free name for %s", base)
}

func trashXDG(full string) error {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		data = filepath.Join(home, ".local", "share")
	}
	dir := filepath.Join(data, "Trash")
	for _, d := range []string{"files", "info"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return err
		}
	}
	base := filepath.Base(full)
	for i := 1; i < 1000; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s.%d", base, i)
		}
		info := filepath.Join(dir, "info", name+".trashinfo")
		f, err := os.OpenFile(info, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		u := (&url.URL{Path: full}).EscapedPath()
		_, err = fmt.Fprintf(f, "[Trash Info]\nPath=%s\nDeletionDate=%s\n", u, time.Now().Format("2006-01-02T15:04:05"))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = local.RenameNoReplace(full, filepath.Join(dir, "files", name))
		}
		if err != nil {
			os.Remove(info)
			if errors.Is(err, fs.ErrExist) || errors.Is(err, syscall.EEXIST) {
				continue
			}
			return crossDevice(err, full)
		}
		return nil
	}
	return fmt.Errorf("trash: no free name for %s", base)
}

func crossDevice(err error, full string) error {
	if errors.Is(err, syscall.EXDEV) {
		return fmt.Errorf("%s is on another file system than the trash: delete it for good instead", full)
	}
	return err
}

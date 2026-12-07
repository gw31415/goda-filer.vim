package local

import (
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
)

// trash moves full to the trash of the user: ~/.Trash on macOS, the
// freedesktop.org trash ($XDG_DATA_HOME/Trash) elsewhere. A file on another
// file system than the trash is not moved (nor deleted): the error says so.
// It returns where full went (the token of restore).
func trash(full string) (string, error) {
	if runtime.GOOS == "darwin" {
		return trashMac(full)
	}
	return trashXDG(full)
}

func trashMac(full string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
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
		to := filepath.Join(dir, name)
		err := rename(full, to)
		if errors.Is(err, fs.ErrExist) || errors.Is(err, syscall.EEXIST) {
			continue
		}
		if err != nil {
			return "", crossDevice(err, full)
		}
		return to, nil
	}
	return "", fmt.Errorf("trash: no free name for %s", base)
}

func trashXDG(full string) (string, error) {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		data = filepath.Join(home, ".local", "share")
	}
	dir := filepath.Join(data, "Trash")
	for _, d := range []string{"files", "info"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return "", err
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
			return "", err
		}
		u := (&url.URL{Path: full}).EscapedPath()
		_, err = fmt.Fprintf(f, "[Trash Info]\nPath=%s\nDeletionDate=%s\n", u, time.Now().Format("2006-01-02T15:04:05"))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		to := filepath.Join(dir, "files", name)
		if err == nil {
			err = rename(full, to)
		}
		if err != nil {
			os.Remove(info)
			if errors.Is(err, fs.ErrExist) || errors.Is(err, syscall.EEXIST) {
				continue
			}
			return "", crossDevice(err, full)
		}
		return to, nil
	}
	return "", fmt.Errorf("trash: no free name for %s", base)
}

// restore moves token (a path in the trash) back to dst, never replacing
// dst, and drops its freedesktop.org info file.
func restore(token, dst string) error {
	if err := rename(token, dst); err != nil {
		return err
	}
	files := filepath.Dir(token)
	if filepath.Base(files) == "files" {
		os.Remove(filepath.Join(filepath.Dir(files), "info", filepath.Base(token)+".trashinfo"))
	}
	return nil
}

func crossDevice(err error, full string) error {
	if errors.Is(err, syscall.EXDEV) {
		return fmt.Errorf("%s is on another file system than the trash: delete it for good instead", full)
	}
	return err
}

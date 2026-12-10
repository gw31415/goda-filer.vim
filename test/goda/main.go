// The binary of the e2e tests: local files and the rclone memory remote
// (also as "ro", read-only, as "cpl", local files whose new lines are
// completed, and as "slow", local files that list and write slowly, as a
// remote far away, a part at a time; as "slowopen", the same, slow to open
// too; as "nest", local files whose directories "*.nest" hold the root
// "slowopen:" of themselves, nested), the history of a Git repository (gitlog:,
// gittree:, gitdiff:), and no trash (deletes are for good). It serves the
// mounts of lua/goda_filer/mount.lua too.
package main

import (
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Shougo/goda.vim/host"
	_ "github.com/rclone/rclone/backend/memory"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/godafiler"
	"github.com/gw31415/goda-filer.vim/plugins"
	"github.com/gw31415/goda-filer.vim/plugins/gitlog"
	"github.com/gw31415/goda-filer.vim/plugins/local"
	"github.com/gw31415/goda-filer.vim/plugins/mount"
	"github.com/gw31415/goda-filer.vim/plugins/rclonefs"
)

func main() {
	opts := godafiler.Options{
		Backends: map[string]backend.Opener{
			"local":  local.Opener(),
			"rclone": rclonefs.Opener(),
			"ro":     readOnly(rclonefs.Opener()),
			"mounts": mount.ListOpener(),
			"cpl":    completing(local.Opener()),
			"slow":   slowly(local.Opener()),
			// (Not in a test of resolve: it would wait.)
			"slowopen": openSlowly(slowly(local.Opener())),
			"nest":     nesting(local.Opener()),
		},
		Markers: []plugins.Marker{plugins.Late(lateMarker{})},
	}
	maps.Copy(opts.Backends, gitlog.Domains{Log: "gitlog", Tree: "gittree", Changes: "gitdiff"}.Openers())
	// Started for a mount (lua/goda_filer/mount.lua).
	mount.Run(opts.Backends)
	host.Main(godafiler.Plugin(opts))
}

// lateMarker marks the entries named "late-*" with "L", too late for the
// listing (a late marker, like git on a busy machine).
type lateMarker struct{}

func (lateMarker) Marks(ctx context.Context, _ backend.Backend, _ string, names []string) (map[string]backend.Mark, error) {
	out := map[string]backend.Mark{}
	for _, n := range names {
		if strings.HasPrefix(n, "late-") {
			out[n] = backend.Mark{Text: "L", Group: "GodaFilerGitModified"}
		}
	}
	if len(out) > 0 {
		time.Sleep(300 * time.Millisecond)
	}
	return out, nil
}

// readOnly opens what o opens, as a backend that cannot be changed.
func readOnly(o backend.Opener) backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
		r, err := o.OpenRoot(ctx, p)
		if err == nil {
			r.B = backend.ReadOnly(r.B)
		}
		return r, err
	})
}

// completing opens what o opens, as a backend that completes its new
// lines: "{text}@{dir}" (more when text is empty).
func completing(o backend.Opener) backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
		r, err := o.OpenRoot(ctx, p)
		if err == nil {
			r.B = completer{r.B}
		}
		return r, err
	})
}

type completer struct{ backend.Backend }

func (c completer) Unwrap() backend.Backend { return c.Backend }

func (completer) Complete(ctx context.Context, dir, text string) ([]backend.Choice, bool, error) {
	return []backend.Choice{{Label: text + "@" + backend.Base(dir), Action: "make it"}}, text == "", nil
}

var (
	_ backend.Completer = completer{}
	_ backend.Pager     = slow{}
	_ backend.Nester    = nester{}
)

// openSlowly opens what o opens, after slowDelay (a remote far away).
func openSlowly(o backend.Opener) backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
		if err := wait(ctx); err != nil {
			return backend.Root{}, err
		}
		return o.OpenRoot(ctx, p)
	})
}

// nesting opens what o (local files) opens, as a backend whose directories
// "*.nest" hold the root "slowopen:" of themselves ("missing.nest": a root
// that cannot be opened).
func nesting(o backend.Opener) backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
		r, err := o.OpenRoot(ctx, p)
		if err == nil {
			r.B = nester{r.B}
		}
		return r, err
	})
}

type nester struct{ backend.Backend }

func (n nester) Unwrap() backend.Backend { return n.Backend }

func (nester) Nest(p string) (string, bool) {
	switch base := backend.Base(p); {
	case base == "missing.nest":
		return "slowopen:/" + p + "/nothing-here", true
	case strings.HasSuffix(base, ".nest"):
		return "slowopen:/" + p, true
	}
	return "", false
}

// slowDelay is how long a List, a Put and a Mkdir of "slow" take.
const slowDelay = 400 * time.Millisecond

// slowly opens what o opens, as a backend that lists and writes slowly.
func slowly(o backend.Opener) backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
		r, err := o.OpenRoot(ctx, p)
		if err == nil {
			r.B = slow{r.B}
		}
		return r, err
	})
}

type slow struct{ backend.Backend }

func (s slow) Unwrap() backend.Backend { return s.Backend }

func wait(ctx context.Context) error {
	select {
	case <-time.After(slowDelay):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s slow) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	if err := wait(ctx); err != nil {
		return nil, err
	}
	return s.Backend.List(ctx, dir)
}

// slowPage is how long each part of a listing of "slow" takes after the
// first.
const slowPage = 150 * time.Millisecond

// ListPages gives the entries one at a time, the last name first (as a
// remote that pages, in an order of its own), the first after slowDelay.
// A directory with an entry "fail-halfway" fails after half of them.
func (s slow) ListPages(ctx context.Context, dir string, page func([]backend.Entry) error) error {
	if err := wait(ctx); err != nil {
		return err
	}
	es, err := s.Backend.List(ctx, dir)
	if err != nil {
		return err
	}
	sort.Slice(es, func(i, j int) bool { return es[i].Name > es[j].Name })
	fail := slices.ContainsFunc(es, func(e backend.Entry) bool { return e.Name == "fail-halfway" })
	for i, e := range es {
		if fail && i == len(es)/2 {
			return errors.New("failed halfway")
		}
		if i > 0 {
			select {
			case <-time.After(slowPage):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := page([]backend.Entry{e}); err != nil {
			return err
		}
	}
	return nil
}

func (s slow) Put(ctx context.Context, p string, r io.Reader, h backend.PutHint) (backend.Entry, error) {
	if err := wait(ctx); err != nil {
		return backend.Entry{}, err
	}
	w, _ := backend.As[backend.Writer](s.Backend)
	return w.Put(ctx, p, r, h)
}

func (s slow) Mkdir(ctx context.Context, dir string) error {
	if err := wait(ctx); err != nil {
		return err
	}
	w, _ := backend.As[backend.Writer](s.Backend)
	return w.Mkdir(ctx, dir)
}

func (s slow) Remove(ctx context.Context, p string) error {
	w, _ := backend.As[backend.Writer](s.Backend)
	return w.Remove(ctx, p)
}

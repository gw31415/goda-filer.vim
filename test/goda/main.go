// The binary of the e2e tests: local files and the rclone memory remote
// (also as "ro", read-only, and as "cpl", local files whose new lines are
// completed), the history of a Git repository (gitlog:,
// gittree:, gitdiff:), and no trash (deletes are for good). It serves the
// mounts of lua/goda_filer/mount.lua too.
package main

import (
	"context"
	"maps"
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

var _ backend.Completer = completer{}

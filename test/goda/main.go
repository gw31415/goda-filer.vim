// The binary of the e2e tests: local files and the rclone memory remote
// (also as "ro", read-only), the history of a Git repository (gitlog:,
// gittree:, gitdiff:), and no trash (deletes are for good).
package main

import (
	"context"
	"strings"
	"time"

	"github.com/Shougo/goda.vim/host"
	_ "github.com/rclone/rclone/backend/memory"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/godafiler"
	"github.com/gw31415/goda-filer.vim/plugins"
	"github.com/gw31415/goda-filer.vim/plugins/gitlog"
	"github.com/gw31415/goda-filer.vim/plugins/local"
	"github.com/gw31415/goda-filer.vim/plugins/rclonefs"
)

func main() {
	git := gitlog.Domains{Log: "gitlog", Tree: "gittree", Changes: "gitdiff"}
	host.Main(godafiler.Plugin(godafiler.Options{
		Backends: map[string]backend.Opener{
			"local":     local.Opener(),
			"rclone":    rclonefs.Opener(),
			"ro":        readOnly(rclonefs.Opener()),
			git.Log:     git.LogOpener(),
			git.Tree:    git.TreeOpener(),
			git.Changes: git.ChangesOpener(),
		},
		Markers: []plugins.Marker{lateMarker{}, gitlog.Marker()},
	}))
}

// lateMarker marks the entries named "late-*" with "L", too late for the
// listing (a late marker, like git on a busy machine).
type lateMarker struct{}

func (lateMarker) Late() bool { return true }

func (lateMarker) Marks(ctx context.Context, _ backend.Backend, _ string, names []string) (map[string]plugins.Mark, error) {
	out := map[string]plugins.Mark{}
	for _, n := range names {
		if strings.HasPrefix(n, "late-") {
			out[n] = plugins.Mark{Text: "L", Group: "GodaFilerGitModified"}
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
		r.B = ro{r.B}
		return r, err
	})
}

type ro struct{ backend.Backend }

func (b ro) Info() backend.Info {
	i := b.Backend.Info()
	i.ReadOnly = true
	return i
}

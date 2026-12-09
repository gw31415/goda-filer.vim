// The configuration module the demo is recorded with: every built-in
// plugin the demo shows (local, rclone, gitstatus, gitlog, the Git marks
// and the trash). demo/nvim/init.lua points g:goda_filer#config_dir here.
//
// rclone gets the backends the demo uses: alias (the remote "cloud" of
// demo/rclone.conf, a local folder standing in for S3 or Google Drive)
// and archive (a .zip read as a folder). The archive is wrapped read-only,
// as in the author's own config: rclone does not tell that it cannot write.
package main

import (
	"context"
	"maps"
	"strings"

	"github.com/Shougo/goda.vim/host"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/godafiler"
	"github.com/gw31415/goda-filer.vim/plugins"
	"github.com/gw31415/goda-filer.vim/plugins/git"
	"github.com/gw31415/goda-filer.vim/plugins/gitlog"
	"github.com/gw31415/goda-filer.vim/plugins/gitstatus"
	"github.com/gw31415/goda-filer.vim/plugins/local"
	"github.com/gw31415/goda-filer.vim/plugins/rclonefs"
	"github.com/gw31415/goda-filer.vim/plugins/trash"

	_ "github.com/rclone/rclone/backend/alias"
	_ "github.com/rclone/rclone/backend/archive"
	_ "github.com/rclone/rclone/backend/local"
)

func main() {
	opts := godafiler.Options{
		Backends: map[string]backend.Opener{
			"local":     local.Opener(),
			"rclone":    archiveReadOnly(rclonefs.Opener()),
			"gitstatus": gitstatus.Opener(),
		},
		Trashes: []plugins.Trash{trash.New()},
		Markers: []plugins.Marker{git.New()},
	}
	maps.Copy(opts.Backends, gitlog.Domains{Log: "gitlog", Tree: "gittree", Changes: "gitdiff"}.Openers())
	host.Main(godafiler.Plugin(opts))
}

// archiveReadOnly opens rclone's archive remotes (":archive,remote=...:")
// read-only.
func archiveReadOnly(o backend.Opener) backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
		r, err := o.OpenRoot(ctx, p)
		if err == nil && strings.HasPrefix(p, ":archive") {
			r.B = backend.ReadOnly(r.B)
		}
		return r, err
	})
}

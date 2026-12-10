package backend

import "context"

// Root is a backend opened for a root path: the directory Dir of the
// backend B. Key is the text before Dir in the spec ("/" for local files,
// "drive:" for an rclone remote): roots with the same Key share one
// backend, so the same file seen from two roots is one entry for the filer
// (a move between them is a move, not a copy).
type Root struct {
	B   Backend
	Key string
	Dir string
}

// Opener opens the path of a root spec: the part after "domain:", where the
// domain is the name the opener is registered with ("/home/me" of
// "local:/home/me", "drive:photos" of "rclone:drive:photos").
type Opener interface {
	OpenRoot(ctx context.Context, path string) (Root, error)
}

// OpenerFunc is an Opener made of a function.
type OpenerFunc func(ctx context.Context, path string) (Root, error)

func (f OpenerFunc) OpenRoot(ctx context.Context, path string) (Root, error) {
	return f(ctx, path)
}

// LocalOpener is the Opener of the local file system itself (package
// local), in whatever domain it is registered. The filer opens by it the
// local directories that the entries of a LocalNester hold, so that such a
// backend never names the domain of the local files: in the domain of the
// one LocalOpener that serves the directory (more than one is an error, as
// the filer cannot tell which is meant). An Opener that wraps one (to open
// it read-only, say) is found only if it is a LocalOpener itself, giving
// LocalRoot of the paths it opens.
type LocalOpener interface {
	Opener
	// LocalRoot is the path of the spec of the local directory dir (an
	// absolute path) in this domain, ok false where it does not serve dir.
	LocalRoot(dir string) (path string, ok bool)
}

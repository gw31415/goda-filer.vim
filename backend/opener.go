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

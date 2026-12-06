package backend

import "context"

// Root is a backend opened for a root spec: the directory Dir of the
// backend B. Key names B: specs that give the same Key share one backend,
// so the same file seen from two roots is one entry for the filer (a move
// between them is a move, not a copy).
type Root struct {
	B   Backend
	Key string
	Dir string
}

// Opener opens a root spec ("/home/me", "drive:photos", ":git,repo=~/x:HEAD").
// It returns ok false when the spec is not one of its own, so that the next
// Opener is tried.
type Opener interface {
	OpenRoot(ctx context.Context, spec string) (r Root, ok bool, err error)
}

// OpenerFunc is an Opener made of a function.
type OpenerFunc func(ctx context.Context, spec string) (Root, bool, error)

func (f OpenerFunc) OpenRoot(ctx context.Context, spec string) (Root, bool, error) {
	return f(ctx, spec)
}

package feature

import (
	"fmt"
	"io"
	"io/fs"
)

// ResourceResolver opts into loading companion files. ModuleName is optional
// and supplies a base name for formats with implicit companion names.
// Open receives untrusted names, including potentially absolute paths. It
// must enforce the caller's access policy and return fs.ErrNotExist for misses.
type ResourceResolver struct {
	ModuleName string
	Open       func(name string) (io.ReadCloser, error)
}

func Resources(features []Feature) ResourceResolver {
	for _, option := range features {
		switch resolver := option.(type) {
		case ResourceResolver:
			return resolver

		case *ResourceResolver:
			if resolver != nil {
				return *resolver
			}
		}
	}

	return ResourceResolver{}
}

func (resolver ResourceResolver) Read(name string, limit int) ([]byte, error) {
	if resolver.Open == nil {
		return nil, fmt.Errorf("resource %q: %w", name, fs.ErrNotExist)
	}

	stream, err := resolver.Open(name)
	if err != nil {
		return nil, fmt.Errorf("resource %q: %w", name, err)
	}

	if stream == nil {
		return nil, fmt.Errorf("resource %q: %w", name, fs.ErrNotExist)
	}

	defer stream.Close()
	data, err := io.ReadAll(io.LimitReader(stream, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("resource %q: %w", name, err)
	}

	if len(data) > limit {
		return nil, fmt.Errorf("resource %q exceeds %d bytes", name, limit)
	}

	return data, nil
}

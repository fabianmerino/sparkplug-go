//go:build noweb

package web

import (
	"errors"
	"io/fs"
)

func distFS() (fs.FS, error) { return nil, errors.New("web console not embedded (noweb build)") }

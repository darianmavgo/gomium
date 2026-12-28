//go:build !windows && !((darwin || linux || freebsd || openbsd || netbsd) && !godeep)

package store

import "errors"

func diskSpace(string) (total, free int64, err error) {
	return 0, 0, errors.ErrUnsupported
}

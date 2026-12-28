//go:build !(unix || windows || godeep)

package sysfs

import (
	"os"

	"github.com/darianmavgo/gomium/internal/wazero/experimental/sys"
)

func unlink(name string) sys.Errno {
	err := os.Remove(name)
	return sys.UnwrapOSError(err)
}

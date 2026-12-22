//go:build !windows

package kernel

import "os"

func currentIsAdmin() bool {
	return os.Geteuid() == 0
}

//go:build windows

package kernel

import "golang.org/x/sys/windows"

func currentIsAdmin() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

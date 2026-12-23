//go:build aix || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package stdio

import "syscall"

func recheckProcessGroup(pgid int) error {
	return syscall.Kill(-pgid, 0)
}

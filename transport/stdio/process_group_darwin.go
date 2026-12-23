//go:build darwin

package stdio

import (
	"errors"

	"golang.org/x/sys/unix"
)

func recheckProcessGroup(pgid int) error {
	if err := unix.Kill(-pgid, 0); err != unix.EPERM {
		return err
	}
	// Darwin can report EPERM when no group member is signalable, even
	// before an exiting orphan has delivered NOTE_EXIT. Cmd.Wait only
	// reaps the leader. Keep waiting for group ESRCH in this case.
	members, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", pgid)
	if err != nil {
		return errors.Join(unix.EPERM, err)
	}
	if len(members) == 0 {
		// The last member may have been reaped during the lookup.
		return unix.Kill(-pgid, 0)
	}
	if !allProcessesExiting(members) {
		return unix.EPERM
	}
	return nil
}

func allProcessesExiting(members []unix.KinfoProc) bool {
	const pWExit = 0x00002000 // P_WEXIT in Darwin sys/proc.h
	for _, member := range members {
		if member.Proc.P_flag&pWExit == 0 {
			return false
		}
	}
	return true
}

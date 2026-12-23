//go:build darwin

package stdio

import (
	"errors"
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/unix"
)

type darwinProcessIdentity struct {
	pid       int
	startTime unix.Timeval
}

func captureProcessExitAssertions(t *testing.T, pids []int) func() {
	t.Helper()
	kq := watchProcessExits(t, pids)
	identities := make([]darwinProcessIdentity, 0, len(pids))
	for _, pid := range pids {
		process, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
		if err != nil {
			t.Fatal(err)
		}
		identities = append(identities, darwinProcessIdentity{
			pid:       pid,
			startTime: process.Proc.P_starttime,
		})
	}
	return func() {
		t.Helper()
		// Take a single nonblocking snapshot. Each one-shot registration
		// must already have delivered NOTE_EXIT when the operation returns.
		events := make([]unix.Kevent_t, len(pids))
		n, err := unix.Kevent(kq, nil, events, &unix.Timespec{})
		if err != nil {
			t.Fatal(err)
		}
		if n != len(pids) {
			t.Errorf("exit events for %v = %+v", pids, events[:n])
		}
		for _, event := range events[:n] {
			if event.Flags&unix.EV_ERROR != 0 || event.Fflags&unix.NOTE_EXIT == 0 {
				t.Errorf("unexpected process event: %+v", event)
			}
		}
		for _, identity := range identities {
			process, err := unix.SysctlKinfoProc("kern.proc.pid", identity.pid)
			if err != nil {
				continue
			}
			if process.Proc.P_starttime != identity.startTime {
				// The original process exited and its PID was reused.
				continue
			}
			t.Errorf("process %d still present at return: state=%d flags=%#x", identity.pid, process.Proc.P_stat, process.Proc.P_flag)
		}
	}
}

func watchProcessExits(t *testing.T, pids []int) int {
	t.Helper()
	kq, err := unix.Kqueue()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(kq) })
	for _, pid := range pids {
		change := unix.Kevent_t{Ident: uint64(pid), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}
		if _, err := unix.Kevent(kq, []unix.Kevent_t{change}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	return kq
}

func TestDarwinProcessGroupPendingUntilReaped(t *testing.T) {
	// Hold the last group member unreaped so the EPERM window stays open.
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessHelper$")
	cmd.Env = append(os.Environ(), "ACP_STDIO_BLOCK_HELPER=1")
	configureProcessCommand(cmd)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	pid := cmd.Process.Pid
	kq := watchProcessExits(t, []int{pid})
	if err := input.Close(); err != nil {
		t.Fatal(err)
	}
	var events [1]unix.Kevent_t
	n, err := unix.Kevent(kq, nil, events[:], &unix.Timespec{Sec: 3})
	if err != nil || n != 1 || events[0].Fflags&unix.NOTE_EXIT == 0 {
		t.Fatalf("waiting for exit: n=%d event=%+v err=%v", n, events[0], err)
	}
	if err := unix.Kill(-pid, 0); !errors.Is(err, unix.EPERM) {
		t.Fatalf("unreaped group probe = %v, want EPERM", err)
	}
	if err := recheckProcessGroup(pid); err != nil {
		t.Fatalf("unreaped group = %v, want pending", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := recheckProcessGroup(pid); !errors.Is(err, unix.ESRCH) {
		t.Fatalf("reaped group = %v, want ESRCH", err)
	}
}

func TestDarwinExitingGroupMembers(t *testing.T) {
	// The orphan observed at return was still SRUN with P_WEXIT set.
	exiting := unix.KinfoProc{Proc: unix.ExternProc{P_stat: 2, P_flag: 0x6004}}
	live := unix.KinfoProc{Proc: unix.ExternProc{P_stat: 2, P_flag: 0x4004}}
	if !allProcessesExiting([]unix.KinfoProc{exiting}) {
		t.Fatal("group with an exiting orphan should remain pending")
	}
	if allProcessesExiting([]unix.KinfoProc{exiting, live}) {
		t.Fatal("live member must preserve the group permission error")
	}
}

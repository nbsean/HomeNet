//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package platform

import "syscall"

// NOTE_EXIT observes the child without reaping it, like WNOWAIT on Linux.
func observeExit(pid int) error {
	kq, err := syscall.Kqueue()
	if err != nil {
		return err
	}
	defer syscall.Close(kq)
	syscall.CloseOnExec(kq)
	var change syscall.Kevent_t
	syscall.SetKevent(&change, pid, syscall.EVFILT_PROC, syscall.EV_ADD|syscall.EV_ONESHOT)
	change.Fflags = syscall.NOTE_EXIT
	var events [1]syscall.Kevent_t
	for {
		_, err := syscall.Kevent(kq, []syscall.Kevent_t{change}, events[:], nil)
		if err == syscall.EINTR {
			continue
		}
		if err == nil && events[0].Flags&syscall.EV_ERROR != 0 {
			err = syscall.Errno(events[0].Data)
		}
		if err == syscall.ESRCH { // child exited before registration
			return nil
		}
		return err
	}
}

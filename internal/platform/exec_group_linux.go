package platform

import "syscall"

// Linux waitid accepts a null siginfo pointer. We only need notification,
// not the status, which cmd.Wait collects after group cleanup.
func observeExit(pid int) error {
	const pPID = 1
	for {
		_, _, err := syscall.Syscall6(syscall.SYS_WAITID, pPID, uintptr(pid), 0, syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		switch err {
		case 0:
			return nil
		case syscall.EINTR:
			continue
		default:
			return err
		}
	}
}

package httpapi

import "golang.org/x/sys/unix"

const projectCheckoutSupported = true

// A second command can create the destination while the clone is running.
func publishProjectCheckout(stage, dest string) error {
	return unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, dest, unix.RENAME_NOREPLACE)
}

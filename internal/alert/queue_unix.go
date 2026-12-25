//go:build unix

package alert

import "syscall"

// accessWrite asks the kernel whether this process may write to path, the
// read-only mounts of the unit's sandbox included. No file is created: in
// the queue a worker would pick it up.
func accessWrite(path string) error {
	const wOK = 0x2
	return syscall.Access(path, wOK)
}

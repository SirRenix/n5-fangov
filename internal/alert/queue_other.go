//go:build !unix

package alert

// accessWrite: no PVE notification queue on this platform.
func accessWrite(string) error { return nil }

//go:build unix

package localfiles

import (
	"os"
	"syscall"
)

func openCardData(root *os.Root, name string) (*os.File, error) {
	// An entry swapped for a FIFO after Lstat must reach the identity check
	// without blocking on a writer.
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

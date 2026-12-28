//go:build unix

package mcpserver

import (
	"os"
	"syscall"
)

// Avoid blocking if a file is replaced by a pipe between Lstat and OpenFile.
const seedReadFlags = os.O_RDONLY | syscall.O_NONBLOCK

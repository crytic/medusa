//go:build !unix

package mcpserver

import "os"

const seedReadFlags = os.O_RDONLY

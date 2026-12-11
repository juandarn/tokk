//go:build !unix

package socket

import "os"

// Ownership is not checked where file owners are not Unix uids.
func ownedByCurrentUser(os.FileInfo) bool { return true }

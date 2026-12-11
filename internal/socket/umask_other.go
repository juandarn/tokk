//go:build !unix

package socket

func umask(m int) int { return m }

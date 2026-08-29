//go:build !windows && !linux

package main

import "fmt"

func processFDOrHandleCount() (int64, string, error) {
	return 0, "file_descriptor", fmt.Errorf("FD probe is unsupported on this operating system")
}

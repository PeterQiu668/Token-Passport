//go:build linux

package main

import "os"

func processFDOrHandleCount() (int64, string, error) {
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return 0, "file_descriptor", err
	}
	return int64(len(entries)), "file_descriptor", nil
}

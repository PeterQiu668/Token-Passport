//go:build windows

package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

func processFDOrHandleCount() (int64, string, error) {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	getCurrentProcess := kernel32.NewProc("GetCurrentProcess")
	getProcessHandleCount := kernel32.NewProc("GetProcessHandleCount")
	handle, _, _ := getCurrentProcess.Call()
	var count uint32
	ok, _, callErr := getProcessHandleCount.Call(handle, uintptr(unsafe.Pointer(&count)))
	if ok == 0 {
		return 0, "windows_handle", fmt.Errorf("GetProcessHandleCount failed: %v", callErr)
	}
	return int64(count), "windows_handle", nil
}

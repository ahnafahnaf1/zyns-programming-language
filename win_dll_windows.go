//go:build windows

package main

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func callWinDLL(args []interface{}) interface{} {
	if len(args) < 2 {
		return float64(0)
	}
	dllName := formatValue(args[0])
	procName := formatValue(args[1])

	var proc *windows.LazyProc
	// Prevent DLL Search Order Hijacking: bare DLL names load strictly from System32
	if !strings.ContainsAny(dllName, `\/:`) {
		dll := windows.NewLazySystemDLL(dllName)
		if err := dll.Load(); err != nil {
			return float64(-1)
		}
		proc = dll.NewProc(procName)
	} else {
		cleanPath := filepath.Clean(dllName)
		dll := windows.NewLazyDLL(cleanPath)
		if err := dll.Load(); err != nil {
			return float64(-1)
		}
		proc = dll.NewProc(procName)
	}

	if err := proc.Find(); err != nil {
		return float64(-2)
	}

	var callArgs []uintptr
	if len(args) > 2 {
		if list, ok := args[2].(*ZynsList); ok {
			for _, item := range list.Items {
				switch v := item.(type) {
				case float64:
					callArgs = append(callArgs, uintptr(int64(v)))
				case string:
					ptr, _ := syscall.UTF16PtrFromString(v)
					callArgs = append(callArgs, uintptr(unsafe.Pointer(ptr)))
				case bool:
					if v {
						callArgs = append(callArgs, 1)
					} else {
						callArgs = append(callArgs, 0)
					}
				default:
					callArgs = append(callArgs, 0)
				}
			}
		}
	}

	ret, _, _ := proc.Call(callArgs...)
	return float64(ret)
}

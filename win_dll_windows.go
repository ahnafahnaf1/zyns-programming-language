//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

func callWinDLL(args []interface{}) interface{} {
	if len(args) < 2 {
		return float64(0)
	}
	dllName := formatValue(args[0])
	procName := formatValue(args[1])

	dll, err := syscall.LoadDLL(dllName)
	if err != nil {
		return float64(-1)
	}
	defer dll.Release()

	proc, err := dll.FindProc(procName)
	if err != nil {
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

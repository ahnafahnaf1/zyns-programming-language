//go:build !windows

package main

func callWinDLL(args []interface{}) interface{} {
	return float64(-1)
}

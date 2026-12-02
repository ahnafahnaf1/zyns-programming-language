//go:build !windows

package main

func RunZynsUIApp(uiFile string) {
	runBrowserFallbackUI(uiFile)
}

func nativeOpenFileDialog() string {
	return ""
}

func nativeSaveFileDialog() string {
	return ""
}

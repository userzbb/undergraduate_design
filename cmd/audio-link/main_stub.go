//go:build !windows

package main

import "fmt"

func main() {
	fmt.Println("audio-link is a Windows-only Wails desktop client")
}

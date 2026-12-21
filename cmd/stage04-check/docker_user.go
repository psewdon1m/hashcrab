package main

import (
	"fmt"
	"os"
	"runtime"
)

func fixtureDockerUser() []string {
	if runtime.GOOS != "linux" {
		return nil
	}
	return []string{"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())}
}

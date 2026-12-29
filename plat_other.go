//go:build !windows

package main

// Stand-ins used only to test the shared code away from Windows.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

func dataRoot() string           { return os.Getenv("LOCALAPPDATA") }
func showError(text string)      { fmt.Println("ERROR", text) }
func hideConsole(*exec.Cmd)      {}
func testOutput(cmd *exec.Cmd)   { cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr }
func openWindow(url string)      { fmt.Println("URL", url) }
func prepareVR() error           { return nil }
func startupEnabled() bool       { _, err := os.Stat(local("startup")); return err == nil }
func sshTool(name string) string { p, _ := exec.LookPath(name); return p }

func openConsole() (*os.File, *os.File, error) { return os.Stdin, os.Stdout, nil }

func setStartup(on bool) error {
	if on {
		return os.WriteFile(local("startup"), nil, 0o600)
	}
	return os.Remove(local("startup"))
}

func ownerProgram(key string) (string, error) {
	if strings.Contains(key, "fpsVR") {
		return os.Getenv("TEST_PROGRAM"), nil
	}
	return "", errors.New("SteamVR on this PC has no overlay with that name")
}

func sharpIcons() {}

func startTray(*site) (func(string, string), func()) {
	return func(title, text string) { fmt.Println("NOTE", title, "/", text) }, func() { fmt.Println("TRAY REMOVED") }
}

func closeWindow() {}

func changeDriver(bool) {}

func waitForExit(pid int) {
	for {
		if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err != nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

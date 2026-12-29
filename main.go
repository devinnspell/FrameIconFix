// Frame Icon Fix: a temporary workaround for ValveSoftware/openvr issue #1942
// (PC overlay apps show a "?" icon in the Steam Frame dashboard while streaming).
//
// The headset's Steam UI asks itself for each tab icon, but the overlay lives
// on the PC, so it gets a "?". This app reaches Steam's debugging port on the
// headset through SSH and gives the page the program's own icon to show
// instead. Steam never waits for this app, and none of its files are changed.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var home = filepath.Join(dataRoot(), "FrameIconFix")

func local(parts ...string) string { return filepath.Join(append([]string{home}, parts...)...) }

var activity struct {
	sync.Mutex
	lines []string
}

func logf(format string, args ...any) {
	line := time.Now().Format("15:04:05  ") + fmt.Sprintf(format, args...)
	activity.Lock()
	activity.lines = append(activity.lines, line)
	if len(activity.lines) > 200 {
		activity.lines = activity.lines[len(activity.lines)-200:]
	}
	activity.Unlock()
	fmt.Println(line)
}

func recentActivity() []string {
	activity.Lock()
	defer activity.Unlock()
	start := max(0, len(activity.lines)-60)
	return append([]string{}, activity.lines[start:]...)
}

func ping(url string) bool {
	resp, err := localClient.Get(url + "ping")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

func readTrim(path string) string {
	data, _ := os.ReadFile(path)
	return strings.TrimSpace(string(data))
}

// steamVR is SteamVR's process id when its driver started us, otherwise 0.
// In that mode the app never shows itself unasked and closes when SteamVR does.
var steamVR int

func main() {
	if len(os.Args) == 4 && os.Args[1] == "--console" {
		os.Exit(consoleStep(os.Args[2], os.Args[3]))
	}
	sharpIcons()
	mode := ""
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	switch mode {
	case "--driver-install", "--driver-remove":
		changeDriver(mode == "--driver-install")
		return
	case "--steamvr": // started by the SteamVR driver, which passes SteamVR's process id
		steamVR, _ = strconv.Atoi(strings.Join(os.Args[2:], ""))
		if steamVR <= 0 {
			os.Exit(2)
		}
	}
	if err := run(mode == "--background" || steamVR != 0); err != nil {
		showError(err.Error())
		os.Exit(1)
	}
}

func run(background bool) error {
	if err := os.MkdirAll(local("icons", "from_programs"), 0o700); err != nil {
		return err
	}
	running := local("running-app.txt")
	if url := readTrim(running); url != "" && ping(url) {
		if !background {
			openWindow(url)
		}
		return nil
	}
	if url := readTrim(local("running.txt")); url != "" && ping(url) {
		return fmt.Errorf("The older version (frame_icon_fix.pyw) is still open. Close its window, then open this app again.")
	}
	app := newApp()
	site, err := newSite(app)
	if err != nil {
		return err
	}
	if err := os.WriteFile(running, []byte(site.url), 0o600); err != nil {
		return err
	}
	if steamVR == 0 && startupEnabled() {
		setStartup(true) // keeps it pointing here if the app was moved
	}
	if steamVR != 0 {
		logf("Started by SteamVR.")
		go func() {
			waitForExit(steamVR)
			logf("SteamVR closed, so this is closing too.")
			site.askQuit()
		}()
	}
	go app.findSteamVR()
	tell, removeTray := startTray(site)
	defer removeTray()
	done := make(chan struct{})
	go func() { app.run(); close(done) }()
	if !background {
		openWindow(site.url)
	}
	told := local("told-background")
	for !site.finished() {
		if steamVR == 0 && site.inBackground() && readTrim(told) == "" {
			tell("Frame Icon Fix is still running", "Click its icon next to the clock to open it. Right-click to quit.")
			os.WriteFile(told, []byte("yes"), 0o600)
		}
		time.Sleep(500 * time.Millisecond)
	}
	app.stop()
	select {
	case <-done:
	case <-time.After(8 * time.Second):
	}
	os.Remove(running)
	if steamVR != 0 {
		closeWindow()
	}
	return nil
}

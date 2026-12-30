package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const driverName = "frameiconfix"

// waitForExit returns when a process ends, or at once if it can't be watched.
func waitForExit(pid int) {
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	defer syscall.CloseHandle(h)
	syscall.WaitForSingleObject(h, syscall.INFINITE)
}

func processRunning(name string) bool {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(snapshot)
	var e syscall.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = syscall.Process32First(snapshot, &e); err == nil; err = syscall.Process32Next(snapshot, &e) {
		if strings.EqualFold(syscall.UTF16ToString(e.ExeFile[:]), name) {
			return true
		}
	}
	return false
}

type vrPaths struct {
	Runtime []string `json:"runtime"`
	Drivers []string `json:"external_drivers"`
}

func readVRPaths() (p vrPaths, err error) {
	data, err := os.ReadFile(filepath.Join(dataRoot(), "openvr", "openvrpaths.vrpath"))
	if err != nil {
		return p, errors.New("SteamVR doesn't seem to be installed on this PC.")
	}
	err = json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &p)
	return p, err
}

func (p vrPaths) registered(folder string) bool {
	for _, d := range p.Drivers {
		if strings.EqualFold(filepath.Clean(d), filepath.Clean(folder)) {
			return true
		}
	}
	return false
}

// register uses SteamVR's own tool to add or remove the driver, then checks it worked.
func register(command, folder string, want bool) error {
	p, err := readVRPaths()
	if err != nil {
		return err
	}
	if p.registered(folder) == want {
		return nil // adding a driver twice confuses SteamVR
	}
	for _, runtime := range p.Runtime {
		tool := filepath.Join(runtime, "bin", "win64", "vrpathreg.exe")
		if _, err := os.Stat(tool); err != nil {
			continue
		}
		cmd := exec.Command(tool, command, folder)
		cmd.Dir = filepath.Dir(tool)
		hideConsole(cmd)
		output, runErr := cmd.CombinedOutput()
		if p, err = readVRPaths(); err == nil && p.registered(folder) == want {
			return nil
		}
		return fmt.Errorf("SteamVR's driver tool didn't make the change. %v %s", runErr, strings.TrimSpace(string(output)))
	}
	return errors.New("SteamVR's driver tool (vrpathreg.exe) wasn't found.")
}

func installDriver(target string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	source := filepath.Dir(filepath.Dir(filepath.Dir(self)))
	files := []string{"driver.vrdrivermanifest", `bin\win64\driver_frameiconfix.dll`, `bin\win64\FrameIconFix.exe`}
	if !strings.EqualFold(source, target) {
		contents := make([][]byte, len(files)) // read everything before touching an older copy
		for i, f := range files {
			if contents[i], err = os.ReadFile(filepath.Join(source, f)); err != nil {
				return fmt.Errorf("A file is missing. Extract the whole zip and try again. %w", err)
			}
		}
		if err := os.MkdirAll(filepath.Join(target, "bin", "win64"), 0o700); err != nil {
			return err
		}
		for i, f := range files {
			if err := os.WriteFile(filepath.Join(target, f), contents[i], 0o700); err != nil {
				return fmt.Errorf("Couldn't copy the driver. Quit Frame Icon Fix and SteamVR, then try again. %w", err)
			}
		}
	}
	return register("adddriver", target, true)
}

func changeDriver(install bool) {
	target := local("driver", driverName)
	if processRunning("vrserver.exe") {
		showError("Close SteamVR first, then run this again.")
		return
	}
	if !install {
		if err := register("removedriver", target, false); err != nil {
			showError("The driver is still installed.\n\n" + err.Error())
			return
		}
		os.RemoveAll(target)
		text := "The driver is removed. Your saved icons are kept."
		if newApp().config.Ready {
			text += "\n\nThis PC can still reach your headset, so the normal app keeps working. To undo that too, open Frame Icon Fix and choose Headset, then Remove from headset."
		}
		showInfo(text)
		return
	}
	if err := installDriver(target); err != nil {
		showError("The driver wasn't installed.\n\n" + err.Error())
		return
	}
	text := "The driver is installed. It starts Frame Icon Fix with SteamVR and closes it when SteamVR closes."
	if startupEnabled() {
		text += "\n\nStart with Windows is still on in the normal app. Turn it off and quit that app, or the driver version won't be the one running."
	}
	if newApp().config.Ready {
		showInfo(text)
		return
	}
	showInfo(text + "\n\nNext, set up your headset. Frame Icon Fix opens when you press OK. Close its window when you're done, then start a stream.")
	app := exec.Command(filepath.Join(target, "bin", "win64", "FrameIconFix.exe"))
	app.Dir = home
	if err := app.Start(); err != nil {
		showError("Couldn't open Frame Icon Fix: " + err.Error())
	}
}

func showInfo(text string) {
	messageBox.Call(0, uintptr(unsafe.Pointer(wide(text))), uintptr(unsafe.Pointer(wide("Frame Icon Fix"))), 0x40)
}

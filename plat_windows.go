package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	user32   = syscall.NewLazyDLL("user32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	allocConsole     = kernel32.NewProc("AllocConsole")
	setConsoleTitle  = kernel32.NewProc("SetConsoleTitleW")
	processImageName = kernel32.NewProc("QueryFullProcessImageNameW")
	messageBox       = user32.NewProc("MessageBoxW")
	regSetKeyValue   = advapi32.NewProc("RegSetKeyValueW")
	regDelKeyValue   = advapi32.NewProc("RegDeleteKeyValueW")
	regGetValue      = advapi32.NewProc("RegGetValueW")
)

func dataRoot() string {
	if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
		return dir
	}
	dir, _ := os.UserHomeDir()
	return filepath.Join(dir, "AppData", "Local")
}

func wide(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func showError(text string) {
	messageBox.Call(0, uintptr(unsafe.Pointer(wide(text))), uintptr(unsafe.Pointer(wide("Frame Icon Fix"))), 0x30)
}

func hideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

func testOutput(*exec.Cmd) {}

func openConsole() (in, out *os.File, err error) {
	if ok, _, e := allocConsole.Call(); ok == 0 {
		return nil, nil, e
	}
	setConsoleTitle.Call(uintptr(unsafe.Pointer(wide("Frame Icon Fix setup"))))
	if in, err = os.OpenFile("CONIN$", os.O_RDWR, 0); err != nil {
		return nil, nil, err
	}
	out, err = os.OpenFile("CONOUT$", os.O_RDWR, 0)
	return in, out, err
}

func sshTool(name string) string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	path := filepath.Join(root, "System32", "OpenSSH", name+".exe")
	if _, err := os.Stat(path); err == nil {
		return path
	}
	path, _ = exec.LookPath(name)
	return path
}

// openWindow shows a plain app window from Edge or Chrome, or a browser tab.
func openWindow(url string) {
	if focusWindow() {
		return
	}
	for _, base := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		for _, tail := range []string{`Microsoft\Edge\Application\msedge.exe`, `Google\Chrome\Application\chrome.exe`} {
			path := filepath.Join(os.Getenv(base), tail)
			if _, err := os.Stat(path); os.Getenv(base) == "" || err != nil {
				continue
			}
			cmd := exec.Command(path, "--app="+url, "--user-data-dir="+local("window"), "--window-size=560,820",
				"--no-first-run", "--no-default-browser-check", "--disable-background-mode")
			if cmd.Start() == nil {
				go cmd.Wait()
				return
			}
		}
	}
	exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

// ---------- start with Windows (this user only) ----------

const (
	runKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue = "FrameIconFix"
	hkcu     = uintptr(syscall.HKEY_CURRENT_USER)
)

func startupEnabled() bool {
	r, _, _ := regGetValue.Call(hkcu, uintptr(unsafe.Pointer(wide(runKey))),
		uintptr(unsafe.Pointer(wide(runValue))), 2 /* a string */, 0, 0, 0)
	return r == 0
}

func setStartup(on bool) error {
	if !on {
		r, _, _ := regDelKeyValue.Call(hkcu, uintptr(unsafe.Pointer(wide(runKey))), uintptr(unsafe.Pointer(wide(runValue))))
		if r != 0 && r != 2 {
			return syscall.Errno(r)
		}
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	command, err := syscall.UTF16FromString(`"` + self + `" --background`)
	if err != nil {
		return err
	}
	r, _, _ := regSetKeyValue.Call(hkcu, uintptr(unsafe.Pointer(wide(runKey))), uintptr(unsafe.Pointer(wide(runValue))),
		1 /* REG_SZ */, uintptr(unsafe.Pointer(&command[0])), uintptr(len(command)*2))
	if r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

// ---------- asking SteamVR which program owns an overlay ----------

func is64BitDLL(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 4096)
	n, _ := f.Read(b)
	if n < 512 {
		return false
	}
	pe := int(binary.LittleEndian.Uint32(b[60:]))
	return pe >= 0 && pe < n-6 && string(b[pe:pe+4]) == "PE\x00\x00" && binary.LittleEndian.Uint16(b[pe+4:]) == 0x8664
}

func findOpenVR() string {
	self, _ := os.Executable()
	options := []string{filepath.Join(filepath.Dir(self), "openvr_api.dll")}
	var config struct {
		Runtime []string `json:"runtime"`
	}
	data, _ := os.ReadFile(filepath.Join(dataRoot(), "openvr", "openvrpaths.vrpath"))
	json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &config)
	var commons []string
	for _, r := range config.Runtime {
		options = append(options, filepath.Join(r, "bin", "win64", "openvr_api.dll"))
		commons = append(commons, filepath.Dir(filepath.Clean(r)))
	}
	for _, path := range options {
		if filepath.IsAbs(path) && is64BitDLL(path) {
			return path
		}
	}
	// Otherwise borrow the copy that ships with any installed VR app.
	library := regexp.MustCompile(`"path"\s+"([^"]+)"`)
	for _, c := range append([]string{}, commons...) {
		data, _ := os.ReadFile(filepath.Join(filepath.Dir(c), "libraryfolders.vdf"))
		for _, m := range library.FindAllStringSubmatch(string(data), -1) {
			commons = append(commons, filepath.Join(strings.ReplaceAll(m[1], `\\`, `\`), "steamapps", "common"))
		}
	}
	found := ""
	for _, c := range commons {
		filepath.WalkDir(c, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if !d.IsDir() && strings.EqualFold(d.Name(), "openvr_api.dll") && is64BitDLL(path) {
				found = path
				return fs.SkipAll
			}
			return nil
		})
		if found != "" {
			break
		}
	}
	return found
}

var vr struct {
	sync.Mutex
	init, get, shutdown *syscall.Proc
}

func prepareVR() error {
	path := findOpenVR()
	if path == "" {
		return errors.New("SteamVR wasn't found on this PC, so apps show initials unless you choose an image.")
	}
	dll, err := syscall.LoadDLL(path)
	if err != nil {
		return fmt.Errorf("SteamVR's helper file couldn't be opened: %w", err)
	}
	vr.Lock()
	defer vr.Unlock()
	for name, proc := range map[string]**syscall.Proc{"VR_InitInternal": &vr.init,
		"VR_GetGenericInterface": &vr.get, "VR_ShutdownInternal": &vr.shutdown} {
		if *proc, err = dll.FindProc(name); err != nil {
			return fmt.Errorf("SteamVR's helper file isn't usable: %w", err)
		}
	}
	return nil
}

// Interface version, then positions of FindOverlay, GetOverlayKey, GetOverlayRenderingPid.
var overlayTables = []struct {
	version        string
	find, key, pid uintptr
}{{"FnTable:IVROverlay_029", 0, 4, 10}, {"FnTable:IVROverlay_027", 0, 3, 9}}

func cString(s string) *byte { p, _ := syscall.BytePtrFromString(s); return p }

// ownerPid connects to SteamVR just long enough for one lookup.
func ownerPid(key string) (uint32, error) {
	vr.Lock()
	defer vr.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, err := syscall.BytePtrFromString(key)
	if err != nil {
		return 0, err
	}
	failure := new(int32)
	vr.init.Call(uintptr(unsafe.Pointer(failure)), 3) // 3 = background app: never starts SteamVR itself
	if *failure != 0 {
		return 0, fmt.Errorf("SteamVR isn't available (code %d)", *failure)
	}
	defer vr.shutdown.Call()
	for _, t := range overlayTables {
		*failure = 0
		address, _, _ := vr.get.Call(uintptr(unsafe.Pointer(cString(t.version))), uintptr(unsafe.Pointer(failure)))
		if address == 0 || *failure != 0 {
			continue
		}
		call := func(slot uintptr, args ...uintptr) uintptr {
			fn := *(*uintptr)(unsafe.Add(*(*unsafe.Pointer)(unsafe.Pointer(&address)), slot*8))
			r, _, _ := syscall.SyscallN(fn, args...)
			return r
		}
		handle := new(uint64)
		if int32(call(t.find, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(handle)))) != 0 {
			return 0, errors.New("SteamVR on this PC has no overlay with that name")
		}
		check := make([]byte, 1024)
		call(t.key, uintptr(*handle), uintptr(unsafe.Pointer(&check[0])), uintptr(len(check)), uintptr(unsafe.Pointer(failure)))
		if got, _, _ := strings.Cut(string(check), "\x00"); got != key {
			return 0, errors.New("SteamVR gave an unexpected answer, so the result was ignored")
		}
		pid := uint32(call(t.pid, uintptr(*handle)))
		if pid == 0 {
			return 0, errors.New("SteamVR didn't say which program owns it")
		}
		return pid, nil
	}
	return 0, errors.New("This SteamVR version isn't supported")
}

func ownerProgram(key string) (string, error) {
	pid, err := ownerPid(key)
	if err != nil {
		return "", err
	}
	process, err := syscall.OpenProcess(0x1000, false, pid) // may only ask for basic information
	if err != nil {
		return "", errors.New("Couldn't look at the program that owns it")
	}
	defer syscall.CloseHandle(process)
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if ok, _, _ := processImageName.Call(uintptr(process), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size))); ok == 0 {
		return "", errors.New("Couldn't find the program that owns it")
	}
	return syscall.UTF16ToString(buf[:size]), nil
}

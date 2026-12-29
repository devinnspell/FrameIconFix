package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

type overlay struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Detail  string `json:"detail"`
	Version int    `json:"version"`
	Live    bool   `json:"live"` // seen in place on the headset since it connected
	program string
	why     string
}

type settings struct {
	Host  string `json:"host"`
	Ready bool   `json:"ready"`
}

type attempt struct {
	at     time.Time
	worked bool
}

type App struct {
	mu       sync.Mutex
	config   settings
	state    string
	busy     string // "setup" or "remove" while a console is open
	vrNote   string
	overlays map[string]*overlay
	windows  map[string]*window
	stopped  bool
	lastSSH  string

	lookup   sync.Mutex
	tried    map[string]attempt
	checking map[string]bool // overlays being looked at right now
	said     map[string]bool // one-time log lines
	wake     chan struct{}
}

func newApp() *App {
	a := &App{config: settings{Host: "frame"}, overlays: map[string]*overlay{}, windows: map[string]*window{},
		tried: map[string]attempt{}, checking: map[string]bool{}, said: map[string]bool{}, wake: make(chan struct{}, 1), vrNote: "Looking for SteamVR on this PC."}
	if data, err := os.ReadFile(local("settings.json")); err == nil {
		json.Unmarshal(data, &a.config)
	}
	if !hostOK.MatchString(a.config.Host) {
		a.config = settings{Host: "frame"}
	}
	a.loadKnown()
	a.state = "setup"
	if a.config.Ready {
		a.state = "connecting"
	}
	return a
}

// save must be called with mu held.
func (a *App) save() {
	data, _ := json.Marshal(a.config)
	os.WriteFile(local("settings.json"), data, 0o600)
}

func (a *App) nudge() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *App) pause(d time.Duration) {
	select {
	case <-a.wake:
	case <-time.After(d):
	}
}

func (a *App) stop() {
	a.mu.Lock()
	a.stopped = true
	a.mu.Unlock()
	a.nudge()
}

var stateLog = map[string]string{
	"setup": "The headset needs setting up.", "connecting": "Connecting to the headset.",
	"offline": "The headset can't be reached.", "restart": "Connected, but Steam's UI isn't answering.",
	"changed": "A different headset answered at this address.", "connected": "Connected to the headset."}

func (a *App) setState(state string) {
	a.mu.Lock()
	changed := a.state != state
	a.state = state
	a.mu.Unlock()
	if changed {
		logf("%s", stateLog[state])
	}
}

// ---------- icons ----------

func (a *App) findSteamVR() {
	err := prepareVR()
	a.mu.Lock()
	a.vrNote = ""
	if err != nil {
		a.vrNote = err.Error()
	}
	a.mu.Unlock()
	if err != nil {
		logf("%s", err)
		return
	}
	a.lookup.Lock()
	clear(a.tried)
	a.lookup.Unlock()
	a.retryInitials()
}

func (a *App) overlay(key string) *overlay { // mu held
	o := a.overlays[key]
	if o == nil {
		o = &overlay{Key: key}
		a.overlays[key] = o
	}
	return o
}

func (a *App) note(key, kind, detail string) {
	a.mu.Lock()
	o := a.overlay(key)
	o.Name = o.program
	if o.Name == "" {
		o.Name = keyName(key)
	}
	changed := o.Kind != kind
	o.Kind, o.Detail = kind, detail
	if changed {
		o.Version++
	}
	name := o.Name
	a.mu.Unlock()
	if changed {
		logf("%s: %s", name, map[string]string{"custom": "using the image you chose",
			"program": "using the program's icon", "initials": "showing initials. " + detail,
			"native": "already has an icon"}[kind])
	}
}

// ---------- giving icons to the headset ----------

// loadKnown remembers overlays fixed before, so their icons can be sent the
// moment the headset connects, before the dashboard asks for them.
func (a *App) loadKnown() {
	var list []overlay
	data, _ := os.ReadFile(local("known.json"))
	json.Unmarshal(data, &list)
	for _, k := range list {
		if k.Key == "" || (loadIcon(local("icons"), k.Key) == nil && loadIcon(local("icons", "from_programs"), k.Key) == nil) {
			continue
		}
		o := a.overlay(k.Key)
		o.Name, o.program = k.Name, k.Name
		o.Kind = "program"
		if loadIcon(local("icons"), k.Key) != nil {
			o.Kind = "custom"
		}
	}
}

func (a *App) saveKnown() {
	a.mu.Lock()
	defer a.mu.Unlock()
	list := []overlay{}
	for _, o := range a.overlays {
		if o.Kind == "program" || o.Kind == "custom" {
			list = append(list, overlay{Key: o.Key, Name: o.Name})
		}
	}
	data, _ := json.Marshal(list)
	os.WriteFile(local("known.json"), data, 0o600)
}

func (a *App) once(id, format string, args ...any) {
	a.mu.Lock()
	first := !a.said[id]
	a.said[id] = true
	a.mu.Unlock()
	if first {
		logf(format, args...)
	}
}

// current returns an overlay's name and the picture it should have, if any.
func (a *App) current(key string) (string, *image) {
	a.mu.Lock()
	o := a.overlays[key]
	name, kind := keyName(key), ""
	if o != nil {
		name, kind = o.Name, o.Kind
	}
	a.mu.Unlock()
	if kind == "" || kind == "native" {
		return name, nil
	}
	return name, a.picture(key)
}

func (a *App) send(w *window, key string) {
	name, icon := a.current(key)
	ok, placed, err := w.set(key, icon)
	switch {
	case err != nil || icon == nil:
	case !ok:
		a.once("bad "+key, "%s: Steam wouldn't show the picture that was sent.", name)
	case placed > 0:
		a.mu.Lock()
		if o := a.overlays[key]; o != nil {
			o.Live = true
		}
		a.mu.Unlock()
		a.once("placed "+key, "%s: icon is in place on the headset.", name)
	}
}

func (a *App) sendAll(w *window) {
	a.mu.Lock()
	var keys []string
	for key, o := range a.overlays {
		if o.Kind != "" && o.Kind != "native" {
			keys = append(keys, key)
		}
	}
	a.mu.Unlock()
	for _, key := range keys {
		a.send(w, key)
	}
}

func (a *App) push(key string) {
	for _, w := range a.openWindows() {
		go a.send(w, key)
	}
}

func (a *App) unhandled(key, how string) {
	name, _ := a.current(key)
	a.once("late "+key+how, "%s: Steam loaded this icon in a way that can't be replaced yet (%s).", name, how)
}

// consider decides what an overlay the headset just asked about should show.
func (a *App) consider(w *window, key string) {
	a.mu.Lock()
	busy := a.checking[key]
	a.checking[key] = true
	a.mu.Unlock()
	if busy {
		return
	}
	defer func() { a.mu.Lock(); delete(a.checking, key); a.mu.Unlock() }()
	if loadIcon(local("icons"), key) != nil {
		a.note(key, "custom", "")
	} else {
		own := w.check(key)
		if own == "ok" {
			a.note(key, "native", "")
		} else if icon, why := a.programIcon(key); icon != nil {
			a.note(key, "program", "")
		} else if own == "missing" {
			a.note(key, "initials", why)
		} else {
			a.once("unknown "+key, "%s: couldn't tell whether the headset has this icon, so it was left alone.", keyName(key))
			return
		}
	}
	a.saveKnown()
	a.push(key)
}

func (a *App) retryInitials() {
	open := a.openWindows()
	a.mu.Lock()
	var keys []string
	for key, o := range a.overlays {
		if o.Kind == "initials" {
			keys = append(keys, key)
		}
	}
	a.mu.Unlock()
	for _, key := range keys {
		if len(open) > 0 {
			go a.consider(open[0], key)
		}
	}
}

func (a *App) programIcon(key string) (*image, string) {
	folder := local("icons", "from_programs")
	a.lookup.Lock()
	defer a.lookup.Unlock()
	last := a.tried[key]
	if !last.worked && time.Since(last.at) > 15*time.Second {
		a.mu.Lock()
		note := a.vrNote
		a.mu.Unlock()
		var data []byte
		var name string
		err := errors.New(note)
		if note == "" {
			data, name, err = findIcon(key)
		}
		a.mu.Lock()
		o := a.overlay(key)
		if name != "" {
			o.program = name
		}
		o.why = ""
		if err != nil {
			o.why = sentence(err.Error())
		}
		a.mu.Unlock()
		a.tried[key] = attempt{time.Now(), err == nil && saveIcon(folder, key, data)}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return loadIcon(folder, key), a.overlay(key).why
}

func (a *App) picture(key string) *image {
	a.mu.Lock()
	kind := ""
	if o := a.overlays[key]; o != nil {
		kind = o.Kind
	}
	a.mu.Unlock()
	var icon *image
	switch kind {
	case "custom":
		icon = loadIcon(local("icons"), key)
	case "program":
		icon = loadIcon(local("icons", "from_programs"), key)
	}
	if icon == nil {
		icon = letterTile(key)
	}
	return icon
}

// choose sets an image for an overlay, or with nil goes back to automatic.
func (a *App) choose(key string, data []byte) bool {
	a.mu.Lock()
	known := a.overlays[key] != nil
	a.mu.Unlock()
	if !known {
		return false
	}
	if data == nil {
		deleteIcon(local("icons"), key)
	} else if !saveIcon(local("icons"), key, data) {
		return false
	} else {
		a.note(key, "custom", "")
	}
	a.mu.Lock()
	a.overlays[key].Version++
	a.mu.Unlock()
	if open := a.openWindows(); data == nil && len(open) > 0 {
		go a.consider(open[0], key)
	} else {
		if data == nil {
			a.note(key, "program", "")
		}
		a.saveKnown()
		a.push(key)
	}
	return true
}

func (a *App) openWindows() []*window {
	a.mu.Lock()
	defer a.mu.Unlock()
	var list []*window
	for _, w := range a.windows {
		if w != nil {
			list = append(list, w)
		}
	}
	return list
}

// ---------- connection ----------

func (a *App) watch(t target, port int) {
	forget := func(w *window) {
		a.mu.Lock()
		if current, ok := a.windows[t.ID]; ok && current == w { // not already replaced
			delete(a.windows, t.ID)
		}
		a.mu.Unlock()
	}
	ws, err := dialWebSocket(port, wsPath(t.WS))
	if err != nil {
		forget(nil)
		return
	}
	defer ws.conn.Close()
	w := newWindow(ws, a)
	a.mu.Lock()
	a.windows[t.ID] = w
	a.mu.Unlock()
	if err := w.start(); err != nil {
		select {
		case <-w.closed:
		default:
			logf("Couldn't watch one of Steam's windows: %v", err)
			ws.conn.Close()
			time.Sleep(20 * time.Second) // then try that window again
		}
		forget(w)
		return
	}
	w.keep()
	forget(w)
}

func (a *App) session(host string) {
	t, err := openTunnel(host)
	if err != nil {
		logf("Couldn't start SSH: %v", err)
		a.setState("offline")
		return
	}
	defer func() {
		a.restore()
		t.close()
		a.mu.Lock()
		for _, o := range a.overlays {
			o.Live = false
		}
		a.mu.Unlock()
		a.mu.Lock()
		clear(a.windows)
		a.mu.Unlock()
	}()
	misses := 0
	for {
		a.mu.Lock()
		carryOn := !a.stopped && a.config.Ready && a.config.Host == host
		a.mu.Unlock()
		if !carryOn {
			return
		}
		if !t.alive() {
			state, detail := t.problem()
			a.mu.Lock()
			if state == "setup" {
				a.config.Ready = false
				a.save()
			}
			fresh := detail != "" && detail != a.lastSSH
			a.lastSSH = detail
			a.mu.Unlock()
			if fresh {
				logf("SSH: %s", detail)
			}
			a.setState(state)
			return
		}
		found := false
		for _, port := range t.ports {
			targets, err := listWindows(port)
			if err != nil {
				continue // closed port, half-open tunnel, or not Steam
			}
			found, misses = true, 0
			a.mu.Lock()
			a.lastSSH = ""
			a.mu.Unlock()
			a.setState("connected")
			for _, target := range targets {
				a.mu.Lock()
				_, known := a.windows[target.ID]
				if !known {
					a.windows[target.ID] = nil
				}
				a.mu.Unlock()
				if !known {
					go a.watch(target, port)
				}
			}
			break
		}
		if !found && t.isOpen() {
			if misses++; misses >= 5 {
				a.setState("restart")
			}
		}
		a.pause(time.Second)
	}
}

// restore gives Steam its own icons back when the app is quit or removed.
func (a *App) restore() {
	a.mu.Lock()
	leaving := a.stopped || !a.config.Ready
	a.mu.Unlock()
	if !leaving {
		return
	}
	var wait sync.WaitGroup
	for _, w := range a.openWindows() {
		wait.Go(func() { w.eval("window.__frameIconFix && __frameIconFix.stop()", nil) })
	}
	finished := make(chan struct{})
	go func() { wait.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
	}
}

func (a *App) run() {
	for {
		a.mu.Lock()
		stopped, ready, busy, host := a.stopped, a.config.Ready, a.busy, a.config.Host
		a.mu.Unlock()
		if stopped {
			return
		}
		if ready && busy == "" {
			a.session(host)
		}
		a.mu.Lock()
		stopped = a.stopped
		a.mu.Unlock()
		if stopped {
			return
		}
		a.pause(5 * time.Second)
	}
}

// startConsole opens the console where ssh asks for the headset password.
func (a *App) startConsole(action, host string) string {
	if !hostOK.MatchString(host) {
		return "That doesn't look like an address. Use frame, or numbers like 192.168.1.40."
	}
	if sshTool("ssh") == "" || sshTool("ssh-keygen") == "" {
		return "Windows' OpenSSH Client is missing. Add it in Settings, under System, Optional features, then try again."
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy != "" {
		return "Finish the window that's already open first."
	}
	if action == "setup" && a.state == "changed" {
		os.Remove(local("known_hosts"))
	}
	a.busy = action
	go a.console(action, host)
	return ""
}

func (a *App) console(action, host string) {
	code := 1
	if self, err := os.Executable(); err == nil {
		cmd := exec.Command(self, "--console", action, host)
		testOutput(cmd)
		if cmd.Run(); cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
	}
	if code == 0 || code == 10 {
		a.mu.Lock()
		a.config = settings{Host: host, Ready: action == "setup"}
		a.save()
		a.mu.Unlock()
		switch {
		case action == "remove":
			for _, name := range []string{"headset_key", "headset_key.pub", "known_hosts"} {
				os.Remove(local(name))
			}
			a.setState("setup")
			logf("Removed from the headset.")
		case code == 10:
			a.setState("restart")
		default:
			a.setState("connecting")
		}
	} else if action == "setup" {
		logf("Setup didn't finish.")
	} else {
		logf("Removing didn't finish.")
	}
	a.mu.Lock()
	a.busy = ""
	a.mu.Unlock()
	a.nudge()
}

// summary is a few words for the icon next to the clock.
func (a *App) summary() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	fixed := 0
	for _, o := range a.overlays {
		if o.Live && o.Kind != "native" {
			fixed++
		}
	}
	switch {
	case a.state == "connected" && fixed == 1:
		return "connected, 1 icon fixed"
	case a.state == "connected" && fixed > 1:
		return fmt.Sprintf("connected, %d icons fixed", fixed)
	case a.state == "connected":
		return "connected"
	case a.state == "setup" || a.state == "changed":
		return "headset needs setting up"
	case a.state == "restart":
		return "restart your headset"
	}
	return "waiting for your headset"
}

func (a *App) isBusy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.busy != ""
}

func (a *App) snapshot() map[string]any {
	startup := startupEnabled()
	a.mu.Lock()
	defer a.mu.Unlock()
	list := []overlay{}
	for _, o := range a.overlays {
		if o.Kind != "" {
			list = append(list, *o)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		x, y := strings.ToLower(list[i].Name), strings.ToLower(list[j].Name)
		return x < y || x == y && list[i].Key < list[j].Key
	})
	return map[string]any{"state": a.state, "busy": a.busy, "host": a.config.Host, "note": a.vrNote,
		"startup": startup, "steamvr": steamVR != 0, "apps": list, "log": recentActivity()}
}

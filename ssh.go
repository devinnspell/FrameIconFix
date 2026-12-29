package main

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var steamPorts = []int{8080, 8081}

var hostOK = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,252}$`)

const installSh = `
umask 077
steam="$HOME/.steam/steam"
marker="$steam/.cef-enable-remote-debugging"
ours="$HOME/.config/frame-icon-fix"
auth="$HOME/.ssh/authorized_keys"
[ -d "$steam/" ] || exit 11
mkdir -p "$HOME/.ssh" "$ours" || exit 12
touch "$auth" || exit 12
grep -v ' @TAG@$' "$auth" > "$auth.iconfix"
printf '%s\n' '@KEYLINE@' >> "$auth.iconfix"
chmod 600 "$auth.iconfix" && mv "$auth.iconfix" "$auth" || exit 12
if [ ! -e "$marker" ]; then
  touch "$marker" "$ours/made-marker" || exit 12
  exit 10
fi
exit 0
`

const removeSh = `
umask 077
auth="$HOME/.ssh/authorized_keys"
ours="$HOME/.config/frame-icon-fix"
if [ -f "$auth" ]; then
  grep -v ' @TAG@$' "$auth" > "$auth.iconfix"
  chmod 600 "$auth.iconfix" && mv "$auth.iconfix" "$auth" || exit 12
fi
if [ -e "$ours/made-marker" ]; then
  rm -f "$HOME/.steam/steam/.cef-enable-remote-debugging" "$ours/made-marker"
fi
rmdir "$ours" 2>/dev/null
exit 0
`

// reachableName: the headset is usually "frame"; some networks only know "frame.local".
func reachableName(host string) string {
	if host == "frame" {
		for _, name := range []string{"frame", "frame.local"} {
			if addrs, err := net.LookupHost(name); err == nil && len(addrs) > 0 {
				return name
			}
		}
	}
	return host
}

func sshArgs(host string, options ...string) []string {
	known := filepath.ToSlash(local("known_hosts"))
	args := append([]string{"-F", "none", "-o", `UserKnownHostsFile="` + known + `"`,
		"-o", "HostKeyAlias=steam-frame", "-o", "ConnectTimeout=10"}, options...)
	return append(args, "steamos@"+reachableName(host))
}

// keyTag creates this app's key on first use and returns it with its label.
func keyTag() (public, tag string, err error) {
	path := local("headset_key")
	if _, e := os.Stat(path + ".pub"); e != nil {
		random := make([]byte, 4)
		rand.Read(random)
		cmd := exec.Command(sshTool("ssh-keygen"), "-q", "-t", "ed25519", "-N", "",
			"-C", "frame-icon-fix-"+hex.EncodeToString(random), "-f", path)
		hideConsole(cmd)
		if err := cmd.Run(); err != nil {
			return "", "", err
		}
	}
	f := strings.Fields(readTrim(path + ".pub"))
	if len(f) != 3 {
		return "", "", errors.New("the saved key is damaged")
	}
	return f[0] + " " + f[1], f[2], nil
}

func remoteScript(action string) (string, error) {
	public, tag, err := keyTag()
	if err != nil {
		return "", err
	}
	allowed := ""
	for _, p := range steamPorts {
		allowed += fmt.Sprintf(`,permitopen="127.0.0.1:%d"`, p)
	}
	line := `restrict,port-forwarding` + allowed + `,command="/bin/false" ` + public + " " + tag
	text := removeSh
	if action == "setup" {
		text = installSh
	}
	return strings.NewReplacer("@KEYLINE@", line, "@TAG@", tag).Replace(text), nil
}

// consoleStep runs in its own console window, where ssh asks for the password.
func consoleStep(action, host string) int {
	in, out, err := openConsole()
	if err != nil {
		showError("Couldn't open a console window: " + err.Error())
		return 1
	}
	if action == "setup" {
		fmt.Fprint(out, "Frame Icon Fix\n\nSetting up your headset.\n")
	} else {
		fmt.Fprint(out, "Frame Icon Fix\n\nRemoving Frame Icon Fix from your headset.\n")
	}
	fmt.Fprint(out, "Windows' own SSH will ask for the user password you set on the headset.\n"+
		"Nothing appears while you type it; press Enter when you're done.\n")
	if _, err := os.Stat(local("known_hosts")); err != nil {
		fmt.Fprint(out, "\nBecause this is the first connection, it first asks whether to trust the\n"+
			"headset. Type yes if this is your own headset on your own network.\n")
	}
	fmt.Fprintln(out)
	code := 1
	script, err := remoteScript(action)
	if err == nil {
		packed := base64.StdEncoding.EncodeToString([]byte(script))
		args := sshArgs(host, "-o", "StrictHostKeyChecking=ask", "-o", "PubkeyAuthentication=no",
			"-o", "PreferredAuthentications=password,keyboard-interactive")
		cmd := exec.Command(sshTool("ssh"), append(args, "echo "+packed+" | base64 -d | sh")...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, out
		err = cmd.Run()
		if cmd.ProcessState != nil {
			code, err = cmd.ProcessState.ExitCode(), nil
		}
	}
	if code == 0 || code == 10 {
		return code
	}
	switch {
	case err != nil:
		fmt.Fprintf(out, "\nThat didn't work: %v\n", err)
	case code == 11:
		fmt.Fprint(out, "\nSteam's folder wasn't found on the headset, so nothing was changed.\n")
	case code == 12:
		fmt.Fprint(out, "\nThe headset wouldn't save the change.\n")
	default:
		fmt.Fprint(out, "\nThat didn't work. Check that the headset is awake, Developer Mode is on,\n"+
			"and the address and password are right.\n")
	}
	fmt.Fprint(out, "\nPress Enter to close this window.")
	bufio.NewReader(in).ReadString('\n')
	return code
}

// tunnel is ssh carrying Steam's debugging port to this PC, for this app only.
type tunnel struct {
	ports  []int
	cmd    *exec.Cmd
	done   chan struct{}
	mu     sync.Mutex
	errors string
}

func openTunnel(host string) (*tunnel, error) {
	t := &tunnel{done: make(chan struct{})}
	options := []string{"-N", "-i", local("headset_key"), "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes", "-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=3"}
	for _, theirs := range steamPorts {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		mine := l.Addr().(*net.TCPAddr).Port
		l.Close()
		t.ports = append(t.ports, mine)
		options = append(options, "-L", fmt.Sprintf("127.0.0.1:%d:127.0.0.1:%d", mine, theirs))
	}
	t.cmd = exec.Command(sshTool("ssh"), sshArgs(host, options...)...)
	hideConsole(t.cmd)
	pipe, err := t.cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := t.cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := pipe.Read(buf)
			t.mu.Lock()
			t.errors += string(buf[:n])
			if len(t.errors) > 6000 {
				t.errors = t.errors[len(t.errors)-6000:]
			}
			t.mu.Unlock()
			if err != nil {
				break
			}
		}
		io.Copy(io.Discard, pipe)
		t.cmd.Wait()
		close(t.done)
	}()
	return t, nil
}

func (t *tunnel) alive() bool {
	select {
	case <-t.done:
		return false
	default:
		return true
	}
}

func (t *tunnel) isOpen() bool {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", t.ports[0]), time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// problem explains why ssh stopped: the state to show and its last message.
func (t *tunnel) problem() (state, detail string) {
	t.mu.Lock()
	text := strings.TrimSpace(t.errors)
	t.mu.Unlock()
	lines := strings.Split(text, "\n")
	detail = strings.TrimSpace(lines[len(lines)-1])
	switch {
	case strings.Contains(text, "IDENTIFICATION HAS CHANGED"):
		return "changed", ""
	case strings.Contains(text, "Permission denied"), strings.Contains(text, "Host key verification failed"):
		return "setup", detail
	}
	return "offline", detail
}

func (t *tunnel) close() {
	if t.alive() {
		t.cmd.Process.Kill()
	}
	select {
	case <-t.done:
	case <-time.After(3 * time.Second):
	}
}

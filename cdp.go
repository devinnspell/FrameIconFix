package main

import (
	"bufio"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Changed only by tests, at build time.
var iconURL = "https://steamloopback.host/overlays/thumbnail"

const probeKey = "iconfix.no.such.overlay"

//go:embed inject.js
var injectJS string

const injectVersion = "3"

// localClient talks to this PC only and never through a proxy.
var localClient = &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 2}}

type target struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
	WS    string `json:"webSocketDebuggerUrl"`
}

func listWindows(port int) ([]target, error) {
	resp, err := localClient.Get(fmt.Sprintf("http://127.0.0.1:%d/json/list", port))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var all, pages []target
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&all); err != nil {
		return nil, err
	}
	for _, t := range all {
		if t.Type == "page" && t.WS != "" {
			pages = append(pages, t)
		}
	}
	return pages, nil
}

// ---------- minimal WebSocket client ----------

type webSocket struct {
	conn net.Conn
	r    *bufio.Reader
	mu   sync.Mutex
}

func dialWebSocket(port int, path string) (*webSocket, error) {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, 16)
	rand.Read(nonce)
	conn.SetDeadline(time.Now().Add(8 * time.Second))
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
		"Sec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", path, addr, base64.StdEncoding.EncodeToString(nonce))
	r := bufio.NewReaderSize(conn, 64<<10)
	resp, err := http.ReadResponse(r, nil)
	if err == nil && resp.StatusCode != 101 {
		err = errors.New(resp.Status)
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return &webSocket{conn: conn, r: r}, nil
}

func (w *webSocket) send(op byte, data []byte) error {
	head := []byte{0x80 | op}
	switch n := len(data); {
	case n < 126:
		head = append(head, 0x80|byte(n))
	case n < 65536:
		head = binary.BigEndian.AppendUint16(append(head, 0x80|126), uint16(n))
	default:
		head = binary.BigEndian.AppendUint64(append(head, 0x80|127), uint64(n))
	}
	mask := make([]byte, 4)
	rand.Read(mask)
	frame := append(head, mask...)
	for i, b := range data {
		frame = append(frame, b^mask[i&3])
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err := w.conn.Write(frame)
	return err
}

func (w *webSocket) recv() ([]byte, error) {
	var message []byte
	for {
		head := make([]byte, 2)
		if _, err := io.ReadFull(w.r, head); err != nil {
			return nil, err
		}
		n := uint64(head[1] & 0x7f)
		if n >= 126 {
			ext := make([]byte, 8)
			size := 2
			if n == 127 {
				size = 8
			}
			if _, err := io.ReadFull(w.r, ext[8-size:]); err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(ext)
		}
		if n > 64<<20 || len(message) > 64<<20 {
			return nil, errors.New("message too large")
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(w.r, data); err != nil {
			return nil, err
		}
		switch head[0] & 0x0f {
		case 8:
			return nil, io.EOF
		case 9:
			if err := w.send(10, data); err != nil {
				return nil, err
			}
		case 0, 1, 2:
			message = append(message, data...)
			if head[0]&0x80 != 0 {
				return message, nil
			}
		}
	}
}

// ---------- one Steam UI window on the headset ----------

type reply struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type window struct {
	ws      *webSocket
	app     *App
	mu      sync.Mutex
	next    int
	waiting map[int]chan reply
	closed  chan struct{}
}

func newWindow(ws *webSocket, app *App) *window {
	return &window{ws: ws, app: app, waiting: map[int]chan reply{}, closed: make(chan struct{})}
}

func (w *window) call(method string, params map[string]any) (json.RawMessage, error) {
	ch := make(chan reply, 1)
	w.mu.Lock()
	w.next++
	id := w.next
	w.waiting[id] = ch
	w.mu.Unlock()
	defer func() { w.mu.Lock(); delete(w.waiting, id); w.mu.Unlock() }()
	data, _ := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err := w.ws.send(1, data); err != nil {
		return nil, err
	}
	select {
	case r := <-ch:
		if r.Error != nil {
			return nil, errors.New(r.Error.Message)
		}
		return r.Result, nil
	case <-w.closed:
		return nil, io.EOF
	case <-time.After(30 * time.Second):
		return nil, errors.New("no answer from Steam")
	}
}

// eval runs JavaScript in this Steam window and decodes its result.
func (w *window) eval(js string, out any) error {
	raw, err := w.call("Runtime.evaluate", map[string]any{"expression": js, "awaitPromise": true, "returnByValue": true})
	if err != nil {
		return err
	}
	var r struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception json.RawMessage `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return err
	}
	if r.Exception != nil {
		return errors.New("Steam's page reported an error")
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(r.Result.Value, out)
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

// check asks whether Steam has its own icon: "ok", "missing" or "unknown".
func (w *window) check(key string) string {
	answer := "unknown"
	w.eval("window.__frameIconFix ? __frameIconFix.check("+quote(key)+") : 'unknown'", &answer)
	return answer
}

// set hands the page a picture for an overlay; nil gives Steam's own back.
func (w *window) set(key string, icon *image) (ok bool, placed int, err error) {
	data := "null"
	if icon != nil {
		data = quote("data:" + icon.mime + ";base64," + base64.StdEncoding.EncodeToString(icon.data))
	}
	var r struct {
		OK     bool `json:"ok"`
		Placed int  `json:"placed"`
	}
	err = w.eval("window.__frameIconFix && __frameIconFix.set("+quote(key)+","+data+")", &r)
	return r.OK, r.Placed, err
}

func (w *window) read() {
	defer close(w.closed)
	for {
		data, err := w.ws.recv()
		if err != nil {
			return
		}
		var msg struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			reply
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		if msg.Method == "Runtime.bindingCalled" {
			go w.report(msg.Params)
		} else if msg.ID != 0 {
			w.mu.Lock()
			ch := w.waiting[msg.ID]
			w.mu.Unlock()
			if ch != nil {
				ch <- msg.reply
			}
		}
	}
}

// start puts our code into the page. Nothing in Steam is paused or intercepted,
// so losing the connection can't leave Steam waiting for us.
func (w *window) start() error {
	go w.read()
	return w.inject()
}

func (w *window) inject() error {
	// The way back to us doesn't survive a page reload, so it's renewed each time.
	name := map[string]any{"name": "frameIconFixSend"}
	w.call("Runtime.removeBinding", name)
	if _, err := w.call("Runtime.addBinding", name); err != nil {
		return err
	}
	return w.eval(strings.NewReplacer("@BASE@", iconURL, "@PROBE@", probeKey, "@VERSION@", injectVersion).Replace(injectJS), nil)
}

// keep puts the code back if Steam reloads the page, until the window closes.
func (w *window) keep() {
	for {
		select {
		case <-w.closed:
			return
		case <-time.After(2 * time.Second):
		}
		present := true
		if w.eval("!!window.__frameIconFix", &present) == nil && !present {
			w.inject()
		}
	}
}

func (w *window) report(raw json.RawMessage) {
	var p struct {
		Name    string `json:"name"`
		Payload string `json:"payload"`
	}
	var r struct {
		Hello bool   `json:"hello"`
		Key   string `json:"key"`
		How   string `json:"how"`
		Late  bool   `json:"late"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Name != "frameIconFixSend" || json.Unmarshal([]byte(p.Payload), &r) != nil {
		return
	}
	switch {
	case r.Hello:
		w.app.sendAll(w)
	case r.Key == "" || len(r.Key) > 512:
	case r.Late:
		w.app.unhandled(r.Key, r.How)
	default:
		w.app.consider(w, r.Key)
	}
}

func wsPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !strings.HasPrefix(u.Path, "/") {
		return "/"
	}
	return u.Path
}

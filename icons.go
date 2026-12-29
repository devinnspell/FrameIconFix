package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

const maxIcon = 2 << 20

var pngMagic = []byte("\x89PNG\r\n\x1a\n")

var iconTypes = []struct{ ext, mime string }{
	{".png", "image/png"}, {".ico", "image/x-icon"}, {".jpg", "image/jpeg"}, {".webp", "image/webp"}}

type image struct {
	data []byte
	mime string
}

func imageType(d []byte) string {
	switch {
	case bytes.HasPrefix(d, pngMagic):
		return "image/png"
	case bytes.HasPrefix(d, []byte("\x00\x00\x01\x00")):
		return "image/x-icon"
	case bytes.HasPrefix(d, []byte("\xff\xd8\xff")):
		return "image/jpeg"
	case len(d) > 12 && string(d[:4]) == "RIFF" && string(d[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

// ---------- icon files ----------

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func iconPath(folder, key, ext string) string {
	sum := sha256.Sum256([]byte(key))
	name := unsafeChars.ReplaceAllString(key, "_")
	if len(name) > 80 {
		name = name[:80]
	}
	return filepath.Join(folder, name+"-"+hex.EncodeToString(sum[:4])+ext)
}

func loadIcon(folder, key string) *image {
	for _, t := range iconTypes {
		if data, err := os.ReadFile(iconPath(folder, key, t.ext)); err == nil {
			return &image{data, t.mime}
		}
	}
	return nil
}

func deleteIcon(folder, key string) {
	for _, t := range iconTypes {
		os.Remove(iconPath(folder, key, t.ext))
	}
}

func saveIcon(folder, key string, data []byte) bool {
	mime := imageType(data)
	if mime == "" || len(data) > maxIcon {
		return false
	}
	deleteIcon(folder, key)
	for _, t := range iconTypes {
		if t.mime == mime {
			return os.WriteFile(iconPath(folder, key, t.ext), data, 0o600) == nil
		}
	}
	return false
}

// ---------- initials ----------

var (
	camel     = regexp.MustCompile(`([a-z])([A-Z])`)
	wordChars = regexp.MustCompile(`[A-Za-z0-9]+`)
	dullWords = map[string]bool{"com": true, "net": true, "org": true, "io": true, "steam": true,
		"overlay": true, "overlays": true, "dashboard": true, "app": true, "key": true, "main": true,
		"vr": true, "openvr": true, "steamvr": true}
)

func keyWords(key string) []string {
	words := wordChars.FindAllString(camel.ReplaceAllString(key, "$1 $2"), -1)
	var good []string
	for _, w := range words {
		if !dullWords[strings.ToLower(w)] && strings.Trim(w, "0123456789") != "" {
			good = append(good, w)
		}
	}
	if len(good) > 0 {
		return good
	}
	if len(words) > 0 {
		return words
	}
	return []string{"?"}
}

func keyName(key string) string {
	words := keyWords(key)
	return strings.Join(words[max(0, len(words)-2):], " ")
}

func letterTile(key string) *image {
	words := keyWords(key)
	text := words[0][:min(2, len(words[0]))]
	if n := len(words); n > 1 {
		text = words[n-2][:1] + words[n-1][:1]
	}
	sum := sha256.Sum256([]byte(key))
	hue := new(big.Int).Mod(new(big.Int).SetBytes(sum[:]), big.NewInt(360))
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="256" height="256" viewBox="0 0 256 256">`+
		`<rect width="256" height="256" rx="48" fill="hsl(%s,45%%,38%%)"/>`+
		`<text x="128" y="132" fill="#fff" font-family="sans-serif" font-weight="700" `+
		`font-size="124" text-anchor="middle" dominant-baseline="central">%s</text></svg>`,
		hue, html.EscapeString(strings.ToUpper(text)))
	return &image{[]byte(svg), "image/svg+xml"}
}

// ---------- icons inside programs ----------

var errNoIcon = errors.New("no icon")

type section struct{ start, span, raw uint32 }

type program struct {
	r        io.ReaderAt
	sections []section
	root     int64
}

func (p *program) bytes(off int64, n int) ([]byte, error) {
	if n < 0 || n > 8<<20 || off < 0 {
		return nil, errNoIcon
	}
	b := make([]byte, n)
	if _, err := p.r.ReadAt(b, off); err != nil {
		return nil, err
	}
	return b, nil
}

func (p *program) offset(rva uint32) (int64, error) {
	for _, s := range p.sections {
		if rva >= s.start && uint64(rva) < uint64(s.start)+uint64(s.span) {
			return int64(rva-s.start) + int64(s.raw), nil
		}
	}
	return 0, errNoIcon
}

type entry struct{ id, rel uint32 }

func (p *program) entries(rel uint32) ([]entry, error) {
	base := p.root + int64(rel&0x7fffffff)
	head, err := p.bytes(base, 16)
	if err != nil {
		return nil, err
	}
	n := int(binary.LittleEndian.Uint16(head[12:])) + int(binary.LittleEndian.Uint16(head[14:]))
	raw, err := p.bytes(base+16, 8*n)
	if err != nil {
		return nil, err
	}
	list := make([]entry, n)
	for i := range list {
		list[i] = entry{binary.LittleEndian.Uint32(raw[8*i:]), binary.LittleEndian.Uint32(raw[8*i+4:])}
	}
	return list, nil
}

func (p *program) child(rel, id uint32) (uint32, bool) {
	list, _ := p.entries(rel)
	for _, e := range list {
		if e.id == id {
			return e.rel, true
		}
	}
	return 0, false
}

func (p *program) firstLeaf(rel uint32) ([]byte, error) {
	for range 4 {
		if rel&0x80000000 == 0 {
			leaf, err := p.bytes(p.root+int64(rel), 8)
			if err != nil {
				return nil, err
			}
			off, err := p.offset(binary.LittleEndian.Uint32(leaf))
			if err != nil {
				return nil, err
			}
			return p.bytes(off, int(binary.LittleEndian.Uint32(leaf[4:])))
		}
		list, err := p.entries(rel)
		if err != nil || len(list) == 0 {
			return nil, errNoIcon
		}
		rel = list[0].rel
	}
	return nil, errNoIcon
}

func openProgram(r io.ReaderAt) (*program, error) {
	p := &program{r: r}
	dos, err := p.bytes(0, 64)
	if err != nil || string(dos[:2]) != "MZ" {
		return nil, errNoIcon
	}
	pe := int64(binary.LittleEndian.Uint32(dos[60:]))
	head, err := p.bytes(pe, 24)
	if err != nil || string(head[:4]) != "PE\x00\x00" {
		return nil, errNoIcon
	}
	count := int(binary.LittleEndian.Uint16(head[6:]))
	optSize := int(binary.LittleEndian.Uint16(head[20:]))
	opt, err := p.bytes(pe+24, optSize)
	if err != nil || optSize < 2 {
		return nil, errNoIcon
	}
	dirs := 96
	if binary.LittleEndian.Uint16(opt) == 0x20b {
		dirs = 112
	}
	if optSize < dirs+20 {
		return nil, errNoIcon
	}
	table, err := p.bytes(pe+24+int64(optSize), 40*count)
	if err != nil {
		return nil, err
	}
	for i := range count {
		f := func(at int) uint32 { return binary.LittleEndian.Uint32(table[40*i+at:]) }
		p.sections = append(p.sections, section{f(12), max(f(8), f(16)), f(20)})
	}
	rva := binary.LittleEndian.Uint32(opt[dirs+16:])
	if rva == 0 {
		return nil, errNoIcon
	}
	p.root, err = p.offset(rva)
	return p, err
}

// programIcon returns the largest icon in a Windows program as PNG or ICO.
func programIcon(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	p, err := openProgram(f)
	if err != nil {
		return nil, err
	}
	groups, ok1 := p.child(0, 14)
	icons, ok2 := p.child(0, 3)
	if !ok1 || !ok2 {
		return nil, errNoIcon
	}
	group, err := p.firstLeaf(groups)
	if err != nil || len(group) < 6 {
		return nil, errNoIcon
	}
	best, bestRank := []byte(nil), -1
	for i := range int(binary.LittleEndian.Uint16(group[4:])) {
		if len(group) < 6+14*(i+1) {
			break
		}
		e := group[6+14*i:][:14]
		width := int(e[0])
		if width == 0 {
			width = 256
		}
		if rank := width<<16 | int(binary.LittleEndian.Uint16(e[6:])); rank > bestRank {
			if _, ok := p.child(icons, uint32(binary.LittleEndian.Uint16(e[12:]))); ok {
				best, bestRank = e, rank
			}
		}
	}
	if best == nil {
		return nil, errNoIcon
	}
	at, _ := p.child(icons, uint32(binary.LittleEndian.Uint16(best[12:])))
	picture, err := p.firstLeaf(at)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(picture, pngMagic) {
		return picture, nil
	}
	ico := append([]byte{0, 0, 1, 0, 1, 0}, best[:8]...)
	ico = binary.LittleEndian.AppendUint32(ico, uint32(len(picture)))
	ico = binary.LittleEndian.AppendUint32(ico, 22)
	return append(ico, picture...), nil
}

func readImage(path string) []byte {
	if info, err := os.Stat(path); err != nil || info.IsDir() || info.Size() > maxIcon {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil || imageType(data) == "" {
		return nil
	}
	return data
}

// folderIcon is for programs without a built-in icon: the picture named in
// their SteamVR manifest, then image files that look like icons.
func folderIcon(folder string) []byte {
	files, _ := os.ReadDir(folder)
	for _, f := range files {
		if !strings.EqualFold(filepath.Ext(f.Name()), ".vrmanifest") {
			continue
		}
		var manifest struct {
			Applications []struct {
				Image string `json:"image_path"`
			} `json:"applications"`
		}
		data, _ := os.ReadFile(filepath.Join(folder, f.Name()))
		json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &manifest)
		for _, a := range manifest.Applications {
			path := a.Image
			if path == "" {
				continue
			}
			if !filepath.IsAbs(path) {
				path = filepath.Join(folder, path)
			}
			if data := readImage(path); data != nil {
				return data
			}
		}
	}
	var candidates []string
	add := func(dir string, list []os.DirEntry) {
		for _, f := range list {
			switch strings.ToLower(filepath.Ext(f.Name())) {
			case ".png", ".ico", ".jpg":
				candidates = append(candidates, filepath.Join(dir, f.Name()))
			}
		}
	}
	add(folder, files)
	for _, f := range files {
		if f.IsDir() {
			sub := filepath.Join(folder, f.Name())
			list, _ := os.ReadDir(sub)
			add(sub, list)
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { // nearest folder first
		return strings.Count(candidates[i], string(filepath.Separator)) < strings.Count(candidates[j], string(filepath.Separator))
	})
	for _, word := range []string{"thumb", "icon", "logo"} {
		for _, path := range candidates {
			if strings.Contains(strings.ToLower(filepath.Base(path)), word) {
				if data := readImage(path); data != nil {
					return data
				}
			}
		}
	}
	return nil
}

// findIcon returns the icon and the program's name for an overlay key.
func findIcon(key string) ([]byte, string, error) {
	path, err := ownerProgram(key)
	if err != nil {
		return nil, "", err
	}
	file := path[strings.LastIndexAny(path, `/\`)+1:]
	name := file
	if strings.EqualFold(filepath.Ext(name), ".exe") {
		name = name[:len(name)-4]
	}
	data, err := programIcon(path)
	if err != nil || len(data) > maxIcon {
		data = folderIcon(filepath.Dir(path))
	}
	if data == nil {
		return nil, name, fmt.Errorf("No icon was found in %s", file)
	}
	return data, name, nil
}

func sentence(text string) string {
	text = strings.TrimSuffix(text, ".")
	if text == "" {
		return ""
	}
	r := []rune(text)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

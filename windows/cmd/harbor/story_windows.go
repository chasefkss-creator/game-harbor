package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"gameharbor/windows/internal/minecraft"
	"image"
	"image/draw"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
	"unsafe"
)

//go:embed story.js
var storyJS string

const (
	storyPageSize    = 20
	storyMaxItems    = 300
	storyMaxPending  = 8
	storyMaxSessions = 1000
	storyMaxStorage  = 512 << 20
	storyMaxFile     = 64 << 20
	storyMaxLog      = 16 << 20
	storyMaxLines    = 150000
	storyMaxLine     = 2048
	storyMaxPlayers  = 128
	storyMaxAwards   = 128
	storyMaxURL      = 11 * 1024 * 1024 / 2
	storyMaxSide     = 1280
	storyPNG         = "data:image/png;base64,"
	storyHost        = "host"
)

var (
	storyMu     sync.Mutex
	storyID     = regexp.MustCompile(`^[a-f0-9]{32}$`)
	storyClock  = regexp.MustCompile(`^\[([0-2][0-9]):([0-5][0-9]):([0-5][0-9])\] `)
	storyServer = regexp.MustCompile(`^\[Server thread/INFO\](?: \[[^\]]+\])?: (.+)$`)
	storyCrash  = regexp.MustCompile(`^\[Server thread/(?:ERROR|FATAL)\](?: \[[^\]]+\])?: Encountered an unexpected exception`)
	storyReady  = regexp.MustCompile(`^Done \([0-9.,]+s\)!`)
	storyEvent  = regexp.MustCompile(`^(?:System chat: )?([A-Za-z0-9_]{1,16}) (joined the game|left the game|has (?:made the advancement|reached the goal|completed the challenge) \[([^\[\]]+)\])$`)
	storyTitle  = regexp.MustCompile(`^[\pL\pN_ '’!?,….-]{1,80}$`)
	storyDotted = regexp.MustCompile(`[\pL\pN_]\.[\pL\pN_]`)

	errStoryAccess = errors.New("This story is private or no longer available.")
	errStoryPhoto  = errors.New("Choose the screenshot again. Harbor couldn’t read this image.")
	errStoryBig    = errors.New("Choose a smaller screenshot or crop it and try again.")
	errStoryShare  = errors.New("Turn on sharing for this story first.")
)

// These vanilla titles contain punctuation that is otherwise rejected.
var storyVanilla = []string{"Minecraft: Trial(s) Edition", "Caves & Cliffs", `Not Quite "Nine" Lives`}

// Guests only see fixed labels, never raw text supplied by a mod.
var storyPublic = append([]string{
	"Stone Age", "Getting an Upgrade", "Acquire Hardware", "Suit Up", "Hot Stuff",
	"Isn't It Iron Pick", "Not Today, Thank You", "Ice Bucket Challenge", "Diamonds!",
	"We Need to Go Deeper", "Cover Me with Diamonds", "Enchanter", "Eye Spy", "The End?",
	"The End", "Free the End", "The Next Generation", "Remote Getaway", "The City at the End of the Game",
	"Sky's the Limit", "Adventure", "Monster Hunter", "Sweet Dreams", "Adventuring Time",
	"A Seedy Place", "Best Friends Forever", "Two by Two", "Fishy Business", "Husbandry",
	"A Terrible Fortress", "Return to Sender", "Into Fire", "Local Brewery", "Withering Heights",
	"Bring Home the Beacon", "A Furious Cocktail", "How Did We Get Here?", "A Balanced Diet",
}, storyVanilla...)

type storyAward struct {
	Player string `json:"player,omitempty"`
	Title  string `json:"title"`
}

type storySession struct {
	ID         string       `json:"id"`
	Started    int64        `json:"started"`
	Ended      int64        `json:"ended"`
	Seconds    int64        `json:"seconds"`
	Partial    bool         `json:"partial"`
	Peak       int          `json:"peak"`
	Players    []string     `json:"players"`
	Milestones []storyAward `json:"milestones"`
	Version    string       `json:"version"`
}

type storyMemory struct {
	ID         string `json:"id"`
	At         int64  `json:"at"`
	Member     string `json:"member"`
	Author     string `json:"author"`
	Caption    string `json:"caption"`
	Visibility string `json:"visibility"` // private, pending or shared
	Size       int64  `json:"size"`
	Reviewed   bool   `json:"reviewed"`
}

type storyRecord struct {
	Shared   bool           `json:"shared"`
	Sessions []storySession `json:"sessions"`
	Memories []storyMemory  `json:"memories"`
}

type storyRequest struct {
	World   string `json:"world"`
	ID      string `json:"id"`
	Before  string `json:"before"`
	Photo   string `json:"photo"`
	Caption string `json:"caption"`
	Allow   bool   `json:"allow"`
	Share   bool   `json:"share"`
	Pending bool   `json:"pending"`
	Preview bool   `json:"preview"`
}

type storyWorld struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Shared  bool   `json:"shared"`
	Pending int    `json:"pending,omitempty"`
}

type storyEntry struct {
	Kind           string       `json:"kind"`
	ID             string       `json:"id"`
	At             int64        `json:"at"`
	Ended          int64        `json:"ended,omitempty"`
	Seconds        int64        `json:"seconds,omitempty"`
	Partial        bool         `json:"partial,omitempty"`
	Players        int          `json:"players,omitempty"`
	Peak           int          `json:"peak,omitempty"`
	MilestoneCount int          `json:"milestoneCount,omitempty"`
	Names          []string     `json:"names,omitempty"`
	Milestones     []storyAward `json:"milestones,omitempty"`
	Version        string       `json:"version,omitempty"`
	Author         string       `json:"author,omitempty"`
	Caption        string       `json:"caption,omitempty"`
	Visibility     string       `json:"visibility,omitempty"`
	Mine           bool         `json:"mine,omitempty"`
	Photo          bool         `json:"photo,omitempty"`
}

type storyStats struct {
	Sessions   int   `json:"sessions"`
	Seconds    int64 `json:"seconds"`
	Peak       int   `json:"peak"`
	Milestones int   `json:"milestones"`
	Partial    bool  `json:"partial"`
}

type storyPage struct {
	Entries []storyEntry `json:"entries"`
	Stats   storyStats   `json:"stats"`
	Next    string       `json:"next,omitempty"`
}

type storyScreen struct {
	Owner    bool         `json:"owner"`
	Preview  bool         `json:"preview"`
	Worlds   []storyWorld `json:"worlds"`
	Selected string       `json:"selected"`
	Story    *storyPage   `json:"story"`
}

// story serves the local host dashboard.
func (a *app) story(operation, payload string) (any, error) {
	q, err := decodeStory(payload)
	if err != nil {
		return nil, err
	}
	return a.handleStory(q, storyHost, "Host", operation)
}

// guestStory requires a caller-verified world grant and a stable, unique guest name.
// Sharing is checked again on every call, including photo reads.
func (a *app) guestStory(worldID, guest, operation, payload string) (any, error) {
	guest = strings.TrimSpace(guest)
	if worldID == "" || guest == "" || len(guest) > 200 {
		return nil, errStoryAccess
	}
	q, err := decodeStory(payload)
	if err != nil {
		return nil, err
	}
	if q.World != "" && q.World != worldID || q.Preview || q.Pending {
		return nil, errStoryAccess
	}
	if !slices.Contains([]string{"view", "photo", "add", "remove"}, operation) {
		return nil, errStoryAccess
	}
	q.World = worldID
	return a.handleStory(q, "guest:"+guest, guest, operation)
}

func decodeStory(payload string) (storyRequest, error) {
	var q storyRequest
	if strings.TrimSpace(payload) == "" {
		return q, nil
	}
	if len(payload) > storyMaxURL+65536 {
		return q, errStoryBig
	}
	d := json.NewDecoder(strings.NewReader(payload))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil {
		return q, errors.New("Check the selected world and try again.")
	}
	if _, err := d.Token(); err != io.EOF {
		return q, errors.New("Check the selected world and try again.")
	}
	return q, nil
}

func (a *app) handleStory(q storyRequest, member, author, operation string) (any, error) {
	owner := member == storyHost
	worlds, libraryErr := minecraft.Library(a.home)
	index := slices.IndexFunc(worlds, func(w minecraft.World) bool { return w.ID == q.World })
	if q.World == "" && operation == "view" && owner {
		if len(worlds) == 0 {
			return storyScreen{Owner: true, Worlds: []storyWorld{}}, libraryErr
		}
		index = 0
	}
	if index < 0 {
		return nil, errStoryAccess
	}
	w := worlds[index]
	dir := w.Directory(a.home)
	var photo []byte
	if operation == "add" {
		var err error
		if q.Caption, err = storyCaption(q.Caption); err != nil {
			return nil, err
		}
		if q.Photo != "" {
			// Reject unauthorized submissions before decoding an image.
			storyMu.Lock()
			r, err := loadStory(dir)
			storyMu.Unlock()
			if err != nil {
				return nil, err
			}
			if !owner && !r.Shared {
				return nil, errStoryAccess
			}
			if photo, err = cleanStoryPhoto(q.Photo); err != nil {
				return nil, err
			}
		}
	}
	storyMu.Lock()
	defer storyMu.Unlock()
	r, err := loadStory(dir)
	if err != nil {
		return nil, err
	}
	if !owner && !r.Shared {
		return nil, errStoryAccess
	}
	switch operation {
	case "view":
		if q.Preview && q.Pending {
			return nil, errStoryAccess
		}
		return a.storyView(worlds, w, r, q, member)
	case "photo":
		m := r.memory(q.ID)
		if m == nil || m.Size == 0 || !m.visible(member) {
			return nil, errStoryAccess
		}
		path := storyPhotoPath(dir, m.ID)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > storyMaxURL {
			return nil, errors.New("This photo is missing from the world folder.")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		return map[string]string{"photo": storyPNG + base64.StdEncoding.EncodeToString(data)}, nil
	case "add":
		err = a.addStory(worlds, dir, &r, q, member, author, photo)
	case "sharing":
		if !owner {
			return nil, errStoryAccess
		}
		r.Shared = q.Allow
		err = saveStory(dir, r)
	case "publish":
		m := r.memory(q.ID)
		if !owner || m == nil {
			return nil, errStoryAccess
		}
		if q.Allow && !r.Shared {
			return nil, errStoryShare
		}
		switch {
		case q.Allow:
			m.Visibility = "shared"
		case m.Member == storyHost:
			m.Visibility = "private"
		default:
			m.Visibility = "pending"
		}
		m.Reviewed = true
		err = saveStory(dir, r)
	case "remove":
		m := r.memory(q.ID)
		if m == nil || !owner && m.Member != member {
			return nil, errStoryAccess
		}
		id, size := m.ID, m.Size
		r.Memories = slices.DeleteFunc(r.Memories, func(m storyMemory) bool { return m.ID == id })
		if err = saveStory(dir, r); err == nil && size > 0 {
			if e := os.Remove(storyPhotoPath(dir, id)); e != nil && !os.IsNotExist(e) {
				return nil, errors.New("The memory was removed, but Windows couldn’t delete its photo file. Close any app using it and delete it from the harbor-story folder.")
			}
		}
	default:
		return nil, errors.New("Choose a story action.")
	}
	if err != nil {
		return nil, err
	}
	return a.storyView(worlds, w, r, storyRequest{Pending: owner && q.Pending}, member)
}

func (r *storyRecord) memory(id string) *storyMemory {
	for i := range r.Memories {
		if r.Memories[i].ID == id {
			return &r.Memories[i]
		}
	}
	return nil
}

func (m storyMemory) visible(member string) bool {
	return member == storyHost || m.Visibility == "shared" || m.Visibility == "pending" && m.Member == member
}

func (a *app) addStory(worlds []minecraft.World, dir string, r *storyRecord, q storyRequest, member, author string, photo []byte) error {
	owner := member == storyHost
	if q.Caption == "" && len(photo) == 0 {
		return errors.New("Write a note or choose a screenshot.")
	}
	if q.Share && !r.Shared {
		return errStoryShare
	}
	if len(r.Memories) >= storyMaxItems {
		return errors.New("This story is full. Remove a memory before adding another one.")
	}
	visibility := "private"
	if !owner {
		waiting := 0
		for _, m := range r.Memories {
			if m.Member == member && m.Visibility == "pending" && !m.Reviewed {
				waiting++
			}
		}
		if waiting >= storyMaxPending {
			return errors.New("Wait for the host to review your other memories first.")
		}
		visibility = "pending"
	} else if q.Share {
		visibility = "shared"
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return err
	}
	m := storyMemory{ID: hex.EncodeToString(raw[:]), At: time.Now().Unix(), Member: member, Author: author, Caption: q.Caption, Visibility: visibility, Size: int64(len(photo))}
	if m.Size > 0 {
		used := m.Size
		for _, w := range worlds {
			files, err := os.ReadDir(filepath.Join(w.Directory(a.home), "harbor-story"))
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			for _, f := range files {
				if info, err := f.Info(); err == nil && strings.HasSuffix(f.Name(), ".png") {
					used += info.Size()
				}
			}
		}
		if used > storyMaxStorage || storyFree(a.home) < 4<<30+uint64(m.Size)*3 {
			return errors.New("There’s no room for more photos. Free space or save a note instead.")
		}
		if err := writeStory(dir, m.ID+".png", photo); err != nil {
			return err
		}
	}
	r.Memories = append(r.Memories, m)
	if err := saveStory(dir, *r); err != nil {
		if m.Size > 0 {
			os.Remove(storyPhotoPath(dir, m.ID))
		}
		return err
	}
	return nil
}

func (a *app) storyView(worlds []minecraft.World, w minecraft.World, r storyRecord, q storyRequest, member string) (any, error) {
	owner := member == storyHost
	if q.Preview {
		owner, member = false, ""
	}
	screen := storyScreen{Owner: owner, Preview: q.Preview, Selected: w.ID, Worlds: []storyWorld{}}
	for _, item := range worlds {
		if item.ID != w.ID && !owner {
			continue
		}
		record := r
		if item.ID != w.ID {
			// An unreadable story reports its error when the host selects it.
			record, _ = loadStory(item.Directory(a.home))
		}
		summary := storyWorld{ID: item.ID, Name: item.Name, Version: item.Pack.Game, Shared: record.Shared}
		if owner {
			for _, m := range record.Memories {
				if m.Visibility == "pending" {
					summary.Pending++
				}
			}
		}
		screen.Worlds = append(screen.Worlds, summary)
	}
	page := &storyPage{Entries: []storyEntry{}}
	screen.Story = page
	entries := []storyEntry{}
	for _, s := range r.Sessions {
		page.Stats.Sessions++
		page.Stats.Seconds += s.Seconds
		page.Stats.Peak = max(page.Stats.Peak, s.Peak)
		page.Stats.Milestones += len(s.Milestones)
		page.Stats.Partial = page.Stats.Partial || s.Partial
		if q.Pending {
			continue
		}
		e := storyEntry{Kind: "session", ID: s.ID, At: s.Started, Ended: s.Ended, Seconds: s.Seconds, Partial: s.Partial, Players: len(s.Players), Peak: s.Peak, MilestoneCount: len(s.Milestones), Version: s.Version}
		if owner {
			e.Names, e.Milestones = s.Players, s.Milestones
		} else {
			for _, award := range s.Milestones {
				if slices.Contains(storyPublic, award.Title) {
					e.Milestones = append(e.Milestones, storyAward{Title: award.Title})
				}
			}
		}
		entries = append(entries, e)
	}
	for _, m := range r.Memories {
		if !m.visible(member) || q.Pending && m.Visibility != "pending" {
			continue
		}
		entries = append(entries, storyEntry{Kind: "memory", ID: m.ID, At: m.At, Author: m.Author, Caption: m.Caption, Visibility: m.Visibility, Mine: m.Member == member, Photo: m.Size > 0})
	}
	slices.Reverse(entries)
	slices.SortStableFunc(entries, func(x, y storyEntry) int {
		if x.At > y.At {
			return -1
		} else if x.At < y.At {
			return 1
		}
		return 0
	})
	if q.Before != "" {
		i := slices.IndexFunc(entries, func(e storyEntry) bool { return e.ID == q.Before })
		if i < 0 {
			return nil, errors.New("The story changed. Refresh to see the latest entries.")
		}
		entries = entries[i+1:]
	}
	if len(entries) > storyPageSize {
		entries = entries[:storyPageSize]
		page.Next = entries[storyPageSize-1].ID
	}
	page.Entries = entries
	return screen, nil
}

func storyPhotoPath(dir, id string) string {
	return filepath.Join(dir, "harbor-story", id+".png")
}

// loadStory never treats a damaged record as empty, so a later save can't erase it.
func loadStory(dir string) (storyRecord, error) {
	var r storyRecord
	bad := errors.New("Couldn’t read this World Story. Its files are still in the world’s harbor-story folder.")
	folder := filepath.Join(dir, "harbor-story")
	info, err := os.Lstat(folder)
	if os.IsNotExist(err) {
		return r, nil
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return r, bad
	}
	path := filepath.Join(folder, "story.json")
	info, err = os.Lstat(path)
	if os.IsNotExist(err) {
		return r, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > storyMaxFile {
		return r, bad
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &r) != nil {
		return storyRecord{}, bad
	}
	for _, m := range r.Memories {
		// Photo paths are built from these IDs.
		if !storyID.MatchString(m.ID) || !slices.Contains([]string{"private", "pending", "shared"}, m.Visibility) {
			return storyRecord{}, bad
		}
	}
	return r, nil
}

func saveStory(dir string, r storyRecord) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeStory(dir, "story.json", data)
}

func writeStory(dir, name string, data []byte) error {
	folder := filepath.Join(dir, "harbor-story")
	if err := os.Mkdir(folder, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(folder)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("The World Story folder must be a regular local folder.")
	}
	f, err := os.CreateTemp(folder, ".story-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(folder, name))
}

func storyCaption(text string) (string, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	bad := false
	text = strings.Map(func(c rune) rune {
		if unicode.Is(unicode.Zs, c) {
			return ' '
		}
		if c != '\n' && c != '\u200c' && c != '\u200d' && !unicode.IsPrint(c) {
			bad = true
		}
		return c
	}, text)
	if bad || utf8.RuneCountInString(text) > 400 {
		return "", errors.New("Use up to 400 characters and plain line breaks.")
	}
	return text, nil
}

// cleanStoryPhoto keeps pixels only. Re-encoding drops metadata and trailing data.
func cleanStoryPhoto(url string) ([]byte, error) {
	if len(url) > storyMaxURL {
		return nil, errStoryBig
	}
	encoded, ok := strings.CutPrefix(url, storyPNG)
	if !ok {
		return nil, errStoryPhoto
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return nil, errStoryPhoto
	}
	conf, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || conf.Width < 1 || conf.Height < 1 {
		return nil, errStoryPhoto
	}
	if conf.Width > storyMaxSide || conf.Height > storyMaxSide {
		return nil, errStoryBig
	}
	source, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errStoryPhoto
	}
	clean := image.NewNRGBA(image.Rect(0, 0, conf.Width, conf.Height))
	draw.Draw(clean, clean.Bounds(), source, source.Bounds().Min, draw.Src)
	var out bytes.Buffer
	if err = png.Encode(&out, clean); err != nil {
		return nil, err
	}
	if out.Len() > (storyMaxURL-len(storyPNG))/4*3 {
		return nil, errStoryBig
	}
	return out.Bytes(), nil
}

var storyDisk = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")

func storyFree(path string) uint64 {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0
	}
	var free uint64
	if ok, _, _ := storyDisk.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&free)), 0, 0); ok == 0 {
		return 0
	}
	return free
}

// captureStory records the server run in logs/latest.log. Call it after Java exits.
// Capturing the same log twice has no effect.
func (a *app) captureStory(w minecraft.World) error {
	dir := w.Directory(a.home)
	logs := filepath.Join(dir, "logs")
	info, err := os.Lstat(logs)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("The Minecraft logs folder must be a regular local folder.")
	}
	path := filepath.Join(logs, "latest.log")
	if info, err = os.Lstat(path); err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("The Minecraft log must be a regular file.")
	}
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	if info, err = in.Stat(); err != nil {
		return err
	}
	s, found, err := readStoryLog(in, info.ModTime())
	if err != nil || !found {
		return err
	}
	s.Version = w.Pack.Game
	storyMu.Lock()
	defer storyMu.Unlock()
	r, err := loadStory(dir)
	if err != nil {
		return err
	}
	for _, old := range r.Sessions {
		if old.ID == s.ID {
			return nil
		}
	}
	r.Sessions = append(r.Sessions, s)
	if len(r.Sessions) > storyMaxSessions {
		r.Sessions = r.Sessions[len(r.Sessions)-storyMaxSessions:]
	}
	return saveStory(dir, r)
}

func validStoryTitle(title string) bool {
	return slices.Contains(storyVanilla, title) || storyTitle.MatchString(title) && title == strings.TrimSpace(title) &&
		strings.IndexFunc(title, unicode.IsLetter) >= 0 && !storyDotted.MatchString(title)
}

// readStoryLog keeps recognized events only. Chat, commands, addresses and other
// lines are discarded. Log lines carry no date, so the file time anchors the end.
func readStoryLog(in io.Reader, modified time.Time) (storySession, bool, error) {
	s := storySession{Players: []string{}, Milestones: []storyAward{}}
	hash := sha256.New()
	limited := &io.LimitedReader{R: in, N: storyMaxLog + 1}
	reader := bufio.NewReaderSize(io.TeeReader(limited, hash), 65536)
	names := map[string]string{}
	online := map[string]bool{}
	first, ready, last, day, previous := int64(-1), int64(-1), int64(0), int64(0), int64(0)
	stopped, seen, skipping := false, false, false
	for count := 0; ; {
		raw, err := reader.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			s.Partial, skipping = true, true
			continue
		}
		if err != nil && err != io.EOF {
			return s, false, err
		}
		if err == io.EOF {
			if len(raw) > 0 || skipping {
				s.Partial = true
			}
			break
		}
		if skipping {
			// The tail of an oversized line is never a complete event.
			skipping = false
			continue
		}
		if count++; count > storyMaxLines {
			s.Partial = true
			break
		}
		if len(raw) > storyMaxLine {
			s.Partial = true
			continue
		}
		line := strings.TrimRight(string(raw), "\r\n")
		stamp := storyClock.FindStringSubmatch(line)
		if stamp == nil {
			continue
		}
		h, _ := strconv.ParseInt(stamp[1], 10, 64)
		m, _ := strconv.ParseInt(stamp[2], 10, 64)
		sec, _ := strconv.ParseInt(stamp[3], 10, 64)
		now := h*3600 + m*60 + sec
		if now+12*3600 < previous {
			day += 24 * 3600
		}
		previous = now
		last = max(last, day+now)
		if first < 0 {
			first = last
		}
		line = line[len(stamp[0]):]
		if storyCrash.MatchString(line) {
			s.Partial = true
			continue
		}
		match := storyServer.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		if match[1] == "Stopping server" {
			stopped = true
			continue
		}
		if ready < 0 && storyReady.MatchString(match[1]) {
			ready = last
			continue
		}
		event := storyEvent.FindStringSubmatch(match[1])
		if event == nil {
			continue
		}
		seen = true
		name, key := event[1], strings.ToLower(event[1])
		switch {
		case event[2] == "joined the game":
			if names[key] == "" {
				if len(names) >= storyMaxPlayers {
					s.Partial = true
					continue
				}
				names[key] = name
				s.Players = append(s.Players, name)
			}
			online[key] = true
			s.Peak = max(s.Peak, len(online))
		case event[3] != "" && !validStoryTitle(event[3]):
			// An omitted mod title says nothing about the rest of the session.
		case !online[key]:
			s.Partial = true // Never infer a player from a stray line.
		case event[3] == "":
			delete(online, key)
		default:
			award := storyAward{Player: names[key], Title: event[3]}
			if slices.Contains(s.Milestones, award) {
				continue
			}
			if len(s.Milestones) >= storyMaxAwards {
				s.Partial = true
				continue
			}
			s.Milestones = append(s.Milestones, award)
		}
	}
	if limited.N <= 0 {
		s.Partial = true
	}
	// A failed start has neither signal. A log rotated at midnight may only have events.
	if ready < 0 && !seen {
		return s, false, nil
	}
	s.ID = hex.EncodeToString(hash.Sum(nil)[:16])
	from := first
	if ready >= 0 {
		from = ready
	}
	s.Started = modified.Unix() - (last - from)
	if stopped && ready >= 0 {
		s.Ended = modified.Unix()
		s.Seconds = last - ready
	} else {
		s.Partial = true
	}
	return s, true, nil
}

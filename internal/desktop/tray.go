package desktop

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"image/color"
	"image/png"
	"io/fs"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/godbus/dbus/v5"
)

// The protocol of KDE, which most other desktops understand as well:
// https://www.freedesktop.org/wiki/Specifications/StatusNotifierItem
const (
	watcher       = "org.kde.StatusNotifierWatcher"
	watcherObject = "/StatusNotifierWatcher"
	item          = "org.kde.StatusNotifierItem"
	itemObject    = "/StatusNotifierItem"
	menu          = "com.canonical.dbusmenu"
	menuObject    = "/MenuBar"
	properties    = "org.freedesktop.DBus.Properties"
)

// The pictures are drawn from the SVG files next to them, in every size:
// rsvg-convert -w <size> -h <size> <name>.svg -o <name>-<size>.png
//
//go:embed icons/*.png
var icons embed.FS

// Entry is a line of the menu. Without Do it cannot be chosen.
type Entry struct {
	Label string
	Do    func()
}

// Look is what the icon shows.
type Look struct {
	Icon        string // ready or problem
	Title, Text string
	Click       func()
	Menu        []Entry
}

// Icon is a visible icon in the system tray. Its functions are called one after
// the other.
type Icon struct {
	conn  *dbus.Conn
	name  string
	calls chan func()
	gone  chan struct{}

	mu       sync.Mutex
	look     Look
	revision uint32
	token    string // proves to the desktop that the user clicked
}

var count atomic.Uint32

// Show adds an icon to the system tray, also to one that starts later.
func Show(l Look) (*Icon, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	i := &Icon{conn: conn, name: fmt.Sprintf("%s-%d-%d", item, os.Getpid(), count.Add(1)), calls: make(chan func(), 8), gone: make(chan struct{}), look: l, revision: 1}
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	err = errors.Join(
		conn.Export(itemMethods{i}, itemObject, item),
		conn.Export(propertyMethods{i.itemProperties}, itemObject, properties),
		conn.Export(menuMethods{i}, menuObject, menu),
		conn.Export(propertyMethods{menuProperties}, menuObject, properties),
		conn.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, watcher)),
	)
	if err == nil {
		_, err = conn.RequestName(i.name, dbus.NameFlagDoNotQueue)
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	i.register()
	go func() { // ends when the connection is closed
		defer close(i.gone)
		for s := range signals {
			if s.Sender == "org.freedesktop.DBus" && len(s.Body) == 3 && s.Body[0] == watcher && s.Body[2] != "" {
				i.register()
			}
		}
	}()
	go func() {
		for {
			select {
			case f := <-i.calls:
				f()
			case <-i.gone:
				return
			}
		}
	}()
	return i, nil
}

func (i *Icon) register() {
	// Without a system tray there is no answer to wait for
	i.conn.Object(watcher, watcherObject).Go(watcher+".RegisterStatusNotifierItem", dbus.FlagNoReplyExpected|dbus.FlagNoAutoStart, nil, i.name)
}

// Close removes the icon.
func (i *Icon) Close() { i.conn.Close() }

// Token returns the proof of the last click, which lets a new window come to
// the front. It is valid once.
func (i *Icon) Token() string {
	i.mu.Lock()
	defer i.mu.Unlock()
	t := i.token
	i.token = ""
	return t
}

// Set changes what the icon shows.
func (i *Icon) Set(l Look) {
	i.mu.Lock()
	i.look = l
	i.revision++
	revision := i.revision
	i.mu.Unlock()
	for _, signal := range []string{"NewIcon", "NewTitle", "NewToolTip"} {
		_ = i.conn.Emit(itemObject, item+"."+signal)
	}
	_ = i.conn.Emit(menuObject, menu+".LayoutUpdated", revision, int32(0))
}

func (i *Icon) current() (Look, uint32) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.look, i.revision
}

// call runs a function without keeping the desktop waiting.
func (i *Icon) call(f func()) {
	if f == nil {
		return
	}
	select {
	case i.calls <- f:
	default: // somebody clicks faster than anything can happen
	}
}

type pixmap struct {
	Width, Height int32
	Data          []byte
}

type tooltip struct {
	Icon        string
	Pictures    []pixmap
	Title, Text string
}

// pictures returns an icon in all sizes, as ARGB.
func pictures(name string) []pixmap {
	var out []pixmap
	files, _ := fs.Glob(icons, "icons/"+name+"-*.png")
	for _, f := range files {
		data, err := icons.ReadFile(f)
		if err != nil {
			continue
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			continue
		}
		b := img.Bounds()
		p := pixmap{Width: int32(b.Dx()), Height: int32(b.Dy())}
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
				p.Data = append(p.Data, c.A, c.R, c.G, c.B)
			}
		}
		out = append(out, p)
	}
	return out
}

func (i *Icon) itemProperties(of string) map[string]dbus.Variant {
	if of != item {
		return nil
	}
	l, _ := i.current()
	return map[string]dbus.Variant{
		"Category":   dbus.MakeVariant("SystemServices"),
		"Id":         dbus.MakeVariant("noa"),
		"Title":      dbus.MakeVariant(l.Title),
		"Status":     dbus.MakeVariant("Active"),
		"WindowId":   dbus.MakeVariant(int32(0)),
		"IconName":   dbus.MakeVariant(""),
		"IconPixmap": dbus.MakeVariant(pictures(l.Icon)),
		"ToolTip":    dbus.MakeVariant(tooltip{Pictures: []pixmap{}, Title: l.Title, Text: l.Text}),
		"ItemIsMenu": dbus.MakeVariant(false),
		"Menu":       dbus.MakeVariant(dbus.ObjectPath(menuObject)),
	}
}

func menuProperties(of string) map[string]dbus.Variant {
	if of != menu {
		return nil
	}
	return map[string]dbus.Variant{
		"Version":       dbus.MakeVariant(uint32(3)),
		"TextDirection": dbus.MakeVariant("ltr"),
		"Status":        dbus.MakeVariant("normal"),
		"IconThemePath": dbus.MakeVariant([]string{}),
	}
}

type propertyMethods struct {
	all func(of string) map[string]dbus.Variant
}

func (p propertyMethods) Get(of, name string) (dbus.Variant, *dbus.Error) {
	v, ok := p.all(of)[name]
	if !ok {
		return v, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{name})
	}
	return v, nil
}

func (p propertyMethods) GetAll(of string) (map[string]dbus.Variant, *dbus.Error) {
	return p.all(of), nil
}

type itemMethods struct{ i *Icon }

func (m itemMethods) Activate(_, _ int32) *dbus.Error {
	l, _ := m.i.current()
	m.i.call(l.Click)
	return nil
}

func (m itemMethods) SecondaryActivate(_, _ int32) *dbus.Error { return nil }
func (m itemMethods) ContextMenu(_, _ int32) *dbus.Error       { return nil } // the desktop draws it
func (m itemMethods) Scroll(_ int32, _ string) *dbus.Error     { return nil }

func (m itemMethods) ProvideXdgActivationToken(token string) *dbus.Error {
	m.i.mu.Lock()
	defer m.i.mu.Unlock()
	m.i.token = token
	return nil
}

type menuMethods struct{ i *Icon }

type node struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
}

// nodes returns the menu: the entries have the numbers from 1, and 0 holds them.
func (m menuMethods) nodes() (all []node, revision uint32) {
	l, revision := m.i.current()
	top := node{Properties: map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}, Children: []dbus.Variant{}}
	all = []node{top}
	for i, e := range l.Menu {
		n := node{ID: int32(i + 1), Children: []dbus.Variant{}, Properties: map[string]dbus.Variant{
			"label":   dbus.MakeVariant(strings.ReplaceAll(e.Label, "_", "__")), // one alone marks a key
			"enabled": dbus.MakeVariant(e.Do != nil),
			"visible": dbus.MakeVariant(true),
		}}
		all = append(all, n)
		all[0].Children = append(all[0].Children, dbus.MakeVariant(n))
	}
	return all, revision
}

func (m menuMethods) GetLayout(parent, depth int32, _ []string) (uint32, node, *dbus.Error) {
	all, revision := m.nodes()
	if parent < 0 || int(parent) >= len(all) {
		return revision, node{}, dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"unknown entry"})
	}
	n := all[parent]
	if depth == 0 {
		n.Children = []dbus.Variant{}
	}
	return revision, n, nil
}

type entryProperties struct {
	ID         int32
	Properties map[string]dbus.Variant
}

func (m menuMethods) GetGroupProperties(ids []int32, _ []string) ([]entryProperties, *dbus.Error) {
	all, _ := m.nodes()
	out := []entryProperties{}
	if len(ids) == 0 {
		for i := range all {
			ids = append(ids, int32(i))
		}
	}
	for _, id := range ids {
		if id >= 0 && int(id) < len(all) {
			out = append(out, entryProperties{id, all[id].Properties})
		}
	}
	return out, nil
}

func (m menuMethods) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	all, _ := m.nodes()
	if id >= 0 && int(id) < len(all) {
		if v, ok := all[id].Properties[name]; ok {
			return v, nil
		}
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{name})
}

func (m menuMethods) Event(id int32, event string, _ dbus.Variant, _ uint32) *dbus.Error {
	l, _ := m.i.current()
	if event == "clicked" && id > 0 && int(id) <= len(l.Menu) {
		m.i.call(l.Menu[id-1].Do)
	}
	return nil
}

type menuEvent struct {
	ID    int32
	Event string
	Data  dbus.Variant
	Time  uint32
}

func (m menuMethods) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	for _, e := range events {
		_ = m.Event(e.ID, e.Event, e.Data, e.Time)
	}
	return []int32{}, nil
}

func (m menuMethods) AboutToShow(_ int32) (bool, *dbus.Error) { return false, nil }

func (m menuMethods) AboutToShowGroup(_ []int32) (updated, unknown []int32, err *dbus.Error) {
	return []int32{}, []int32{}, nil
}

// Alone makes sure that a program runs once in this session, until the context
// ends.
func Alone(ctx context.Context, name string) (bool, error) {
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return false, err
	}
	got, err := conn.RequestName(name, dbus.NameFlagDoNotQueue)
	if err != nil || got != dbus.RequestNameReplyPrimaryOwner {
		conn.Close()
		return false, err
	}
	return true, nil
}

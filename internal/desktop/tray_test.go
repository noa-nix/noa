package desktop

import (
	"slices"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type fakeWatcher struct{ registered chan string }

func (f fakeWatcher) RegisterStatusNotifierItem(name string) *dbus.Error {
	f.registered <- name
	return nil
}

func wait[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case x := <-c:
		return x
	case <-time.After(5 * time.Second):
		t.Fatal("nothing happened")
		panic("")
	}
}

func TestIcon(t *testing.T) {
	conn := desktop(t).conn
	clicked := make(chan string, 4)
	look := Look{Icon: "ready", Title: "An update", Text: "2 new", Click: func() { clicked <- "icon" },
		Menu: []Entry{{"Update_now", func() { clicked <- "entry" }}, {"Checking", nil}}}
	i, err := Show(look) // before there is a system tray
	if err != nil {
		t.Fatal(err)
	}
	w := fakeWatcher{make(chan string, 4)}
	if err := conn.Export(w, watcherObject, watcher); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.RequestName(watcher, 0); err != nil {
		t.Fatal(err)
	}
	name := wait(t, w.registered)

	icon, entries := conn.Object(name, itemObject), conn.Object(name, menuObject)
	var all map[string]dbus.Variant
	if err := icon.Call(properties+".GetAll", 0, item).Store(&all); err != nil {
		t.Fatal(err)
	}
	if all["Title"].Value() != "An update" || all["Status"].Value() != "Active" || all["Menu"].Value() != dbus.ObjectPath(menuObject) {
		t.Error(all["Title"], all["Status"], all["Menu"])
	}
	sent := i.itemProperties(item) // reading loses the exact types
	if s := sent["IconPixmap"].Signature().String(); s != "a(iiay)" {
		t.Error(s)
	}
	if s := sent["ToolTip"].Signature().String(); s != "(sa(iiay)ss)" {
		t.Error(s)
	}
	layout := entries.Call(menu+".GetLayout", 0, int32(0), int32(-1), []string{})
	if layout.Err != nil || len(layout.Body) != 2 {
		t.Fatal(layout.Err, layout.Body)
	}
	top := layout.Body[1].([]any)
	children := top[2].([]dbus.Variant)
	first := children[0].Value().([]any)[1].(map[string]dbus.Variant)
	second := children[1].Value().([]any)[1].(map[string]dbus.Variant)
	if len(children) != 2 || first["label"].Value() != "Update__now" || first["enabled"].Value() != true || second["enabled"].Value() != false {
		t.Error(top)
	}

	icon.Call(item+".ProvideXdgActivationToken", 0, "proof")
	icon.Call(item+".Activate", 0, int32(1), int32(1))
	if got := wait(t, clicked); got != "icon" {
		t.Error(got)
	}
	if a, b := i.Token(), i.Token(); a != "proof" || b != "" {
		t.Error(a, b)
	}
	for _, id := range []int32{2, 3, -1, 0, 1} { // only the last one does something
		if err := entries.Call(menu+".Event", 0, id, "clicked", dbus.MakeVariant(0), uint32(0)).Err; err != nil {
			t.Error(err)
		}
	}
	if got := wait(t, clicked); got != "entry" || len(clicked) > 0 {
		t.Error(got, len(clicked))
	}

	look.Title = "Another"
	i.Set(look)
	var title dbus.Variant
	if err := icon.Call(properties+".Get", 0, item, "Title").Store(&title); err != nil || title.Value() != "Another" {
		t.Error(title, err)
	}
	i.Close()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var names []string
		if err := conn.BusObject().Call("org.freedesktop.DBus.ListNames", 0).Store(&names); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(names, name) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the icon stays")
		}
	}
}

func TestPictures(t *testing.T) {
	for _, name := range []string{"ready", "problem"} {
		all := pictures(name)
		if len(all) != 4 {
			t.Error(name, len(all))
		}
		for _, p := range all {
			if int(p.Width*p.Height*4) != len(p.Data) {
				t.Error(name, p.Width, p.Height, len(p.Data))
			}
		}
	}
}

func TestAlone(t *testing.T) {
	desktop(t)
	for i, want := range []bool{true, false} {
		if got, err := Alone(t.Context(), "io.example.One"); err != nil || got != want {
			t.Error(i, got, err)
		}
	}
}

func TestTerminal(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("TERMINAL", "")
	if _, err := terminal([]string{"noa"}); err == nil {
		t.Error("there is none")
	}
	for _, name := range []string{"konsole", "gnome-terminal", "mine"} {
		if err := writeProgram(dir + "/" + name); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		variable string
		want     []string
	}{
		{"", []string{dir + "/konsole", "-e", "noa", "update"}},
		{"gnome-terminal", []string{dir + "/gnome-terminal", "--", "noa", "update"}},
		{"mine", []string{dir + "/mine", "-e", "noa", "update"}},
		{"missing", []string{dir + "/konsole", "-e", "noa", "update"}},
	} {
		t.Setenv("TERMINAL", c.variable)
		if got, err := terminal([]string{"noa", "update"}); err != nil || !slices.Equal(got, c.want) {
			t.Error(c.variable, got, err)
		}
	}
}

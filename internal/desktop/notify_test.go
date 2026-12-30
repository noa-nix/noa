package desktop

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type fake struct {
	conn   *dbus.Conn
	shown  chan string
	closed chan uint32
}

func (f *fake) Notify(_ string, _ uint32, _, title, text string, actions []string, _ map[string]dbus.Variant, _ int32) (uint32, *dbus.Error) {
	f.shown <- title + "|" + text + "|" + strings.Join(actions, ",")
	return 7, nil
}

func (f *fake) CloseNotification(id uint32) *dbus.Error {
	f.closed <- id
	return nil
}

func desktop(t *testing.T) *fake {
	t.Helper()
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon is missing")
	}
	dir := t.TempDir()
	conf := `<busconfig><type>session</type><listen>unix:path=` + dir + `/bus</listen><auth>EXTERNAL</auth>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`
	if err := os.WriteFile(dir+"/bus.conf", []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), bin, "--config-file="+dir+"/bus.conf", "--nofork", "--print-address")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	f := &fake{conn, make(chan string, 1), make(chan uint32, 1)}
	if err := conn.Export(f, object, service); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.RequestName(service, 0); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestOffer(t *testing.T) {
	f := desktop(t)
	pressed, done := make(chan bool, 1), make(chan bool)
	go func() {
		Offer(t.Context(), "Ready", "a < b", "Switch now", func() { pressed <- true })
		close(done)
	}()
	if got := <-f.shown; got != "Ready|a &lt; b|go,Switch now" {
		t.Errorf("%q", got)
	}
	time.Sleep(200 * time.Millisecond) // until it listens
	other, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	_ = other.Emit(object, service+".ActionInvoked", uint32(7), "go")
	_ = f.conn.Emit(object, service+".ActionInvoked", uint32(8), "go")
	select {
	case <-pressed:
		t.Fatal("another program or another notification pressed the button")
	case <-time.After(300 * time.Millisecond):
	}
	_ = f.conn.Emit(object, service+".ActionInvoked", uint32(7), "go")
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting")
	}
	if len(pressed) != 1 {
		t.Error("the button did nothing")
	}
}

func TestOfferDisappears(t *testing.T) {
	f := desktop(t)
	ctx, stop := context.WithCancel(t.Context())
	go Offer(ctx, "Ready", "", "Switch now", func() { t.Error("nobody pressed it") })
	<-f.shown
	time.Sleep(200 * time.Millisecond)
	stop()
	select {
	case id := <-f.closed:
		if id != 7 {
			t.Error(id)
		}
	case <-time.After(5 * time.Second):
		t.Error("it stays although the question was answered")
	}
}

func TestTellWithoutADesktop(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/does/not/exist")
	Tell("a", "b")
}

func writeProgram(path string) error { return os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700) }

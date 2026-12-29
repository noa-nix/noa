// Package desktop shows notifications.
package desktop

import (
	"context"
	"html"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	service = "org.freedesktop.Notifications"
	object  = "/org/freedesktop/Notifications"
)

func send(ctx context.Context, conn *dbus.Conn, title, text string, actions []string, timeout int32) (id uint32, err error) {
	err = conn.Object(service, object).CallWithContext(ctx, service+".Notify", 0, "noa", uint32(0), "system-software-update",
		title, html.EscapeString(text), actions, map[string]dbus.Variant{}, timeout).Store(&id)
	return id, err
}

// Tell shows a notification. Without a desktop nothing happens.
func Tell(title, text string) {
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return
	}
	defer conn.Close()
	_, _ = send(ctx, conn, title, text, []string{}, -1)
}

// Offer shows a notification with a button until the button is pressed or the
// context ends.
func Offer(ctx context.Context, title, text, button string, pressed func()) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return
	}
	defer conn.Close()
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	if conn.AddMatchSignal(dbus.WithMatchObjectPath(object), dbus.WithMatchInterface(service)) != nil {
		return
	}
	call, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	id, err := send(call, conn, title, text, []string{"go", button}, 0)
	if err != nil {
		return
	}
	// Only the notification service itself may say that the button was pressed
	var owner string
	if conn.BusObject().CallWithContext(call, "org.freedesktop.DBus.GetNameOwner", 0, service).Store(&owner) != nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			bye, stop := context.WithTimeout(context.Background(), time.Second)
			defer stop()
			conn.Object(service, object).CallWithContext(bye, service+".CloseNotification", 0, id)
			return
		case s, ok := <-signals:
			if !ok {
				return
			}
			if s.Sender != owner || len(s.Body) < 2 || s.Body[0] != id {
				continue
			}
			switch s.Name {
			case service + ".ActionInvoked":
				if s.Body[1] == "go" {
					pressed()
					return
				}
			case service + ".NotificationClosed":
				return
			}
		}
	}
}

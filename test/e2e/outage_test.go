//go:build integration

package e2e

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/crate/event"
	wardevent "github.com/luminyra/ward/event"
	"github.com/nats-io/nats.go/jetstream"
)

// internal returns the status and the body of a page of the internal
// listener.
func (e *env) internal(path string) (int, string) {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodGet, "http://"+e.addrs["internal"].String()+path, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// connected waits for the gauge of the NATS connection to be value, with
// crate ready all the while.
func (e *env) connected(value string) {
	e.t.Helper()
	eventually(e.t, "messaging_client_connected "+value, func() bool {
		if code, body := e.internal("/readyz"); code != http.StatusOK {
			e.t.Fatalf("not ready: %d %s", code, body)
		}
		_, metrics := e.internal("/metrics")
		return slices.ContainsFunc(strings.Split(metrics, "\n"), func(line string) bool {
			return strings.HasPrefix(line, "messaging_client_connected{") && strings.HasSuffix(line, " "+value)
		})
	})
}

// published waits until the stream of crate's events holds as many of a type
// as were told of.
func (e *env) published(typ event.Type, want int) {
	e.t.Helper()
	eventually(e.t, fmt.Sprintf("%d events %s", want, typ), func() bool {
		stream, err := e.js.Stream(e.t.Context(), "CRATE_EVENTS")
		if err != nil {
			return false
		}
		info, err := stream.Info(e.t.Context(), jetstream.WithSubjectFilter(event.Subject("", "shop", typ)))
		if err != nil {
			return false
		}
		n := 0
		for _, of := range info.State.Subjects {
			n += int(of)
		}
		if n > want {
			e.t.Fatalf("%d events %s, want %d", n, typ, want)
		}
		return n == want
	})
}

// TestNATSOutages starts crate without NATS, brings NATS up, stops it and
// starts it again: crate is ready and takes files throughout, and what
// happened meanwhile is told once there is a connection.
func TestNATSOutages(t *testing.T) {
	nats := newNATS(t)
	e := startOn(t, nats, "")
	ada, bob := unique("ada"), unique("bob")

	e.connected("0")
	e.upload(e.token("shop", ada), "avatar", "image/png", pngOf(t, 2, 2))
	hers := e.upload(e.token("shop", bob), "avatar", "image/png", pngOf(t, 2, 2))
	eventually(t, "the missing connection in the log", func() bool { return strings.Contains(e.log.String(), "not connected to NATS yet") })

	nats.start(t)
	e.connected("1")
	eventually(t, "the test's own connection", e.nc.IsConnected)
	e.published(event.FileCompleted, 2)
	e.wardDeletes(wardevent.UserDeleted, "shop", bob)
	eventually(t, "the file of whom ward deleted to go", func() bool { return !e.stored("shop", hers.Key) })

	nats.stop()
	e.connected("0")
	e.upload(e.token("shop", ada), "avatar", "image/png", pngOf(t, 3, 3))
	eventually(t, "the lost connection in the log", func() bool { return strings.Contains(e.log.String(), "disconnected from NATS") })

	nats.start(t)
	e.connected("1")
	e.published(event.FileCompleted, 3)

	// crate stops in good time without it, which the harness checks.
	nats.stop()
	e.connected("0")
}

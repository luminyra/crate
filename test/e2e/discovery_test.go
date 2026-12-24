//go:build integration

package e2e

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// consul is as much of a Consul agent as crate uses: it takes the registration
// of crate, and knows one instance of ward-http.
type consul struct {
	ward *url.URL

	mu         sync.Mutex
	registered map[string]string // ID -> name and address
}

func (c *consul) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch path := r.URL.Path; {
	case path == "/v1/agent/service/register":
		var in struct {
			ID, Name, Address string
			Port              int
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.registered[in.ID] = in.Name + " " + net.JoinHostPort(in.Address, strconv.Itoa(in.Port))
	case strings.HasPrefix(path, "/v1/agent/service/deregister/"):
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.registered, strings.TrimPrefix(path, "/v1/agent/service/deregister/"))
	case path == "/v1/health/service/ward-http":
		if r.URL.Query().Get("index") == "1" {
			<-r.Context().Done() // nothing changes
			return
		}
		w.Header().Set("X-Consul-Index", "1")
		_, _ = fmt.Fprintf(w, `[{"Service": {"ID": "ward-1", "Service": "ward-http", "Address": %q, "Port": %s}}]`, c.ward.Hostname(), c.ward.Port())
	}
}

func (c *consul) list() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, s := range c.registered {
		out = append(out, s)
	}
	return out
}

// crate registers its gRPC address while it serves, and reads ward's keys from
// the ward that Consul knows.
func TestDiscovery(t *testing.T) {
	e := start(t)
	config, err := os.ReadFile(e.config)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(config), `jwks_url = "`)
	keys, _, _ := strings.Cut(rest, `"`)
	ward, err := url.Parse(keys)
	if err != nil {
		t.Fatal(err)
	}
	agent := &consul{ward: ward, registered: map[string]string{}}
	server := httptest.NewServer(agent)
	defer server.Close()
	changed := strings.Replace(string(config), keys, "disc:///ward-http/.well-known/jwks.json", 1) +
		"\n[discovery]\nenabled = true\naddress = \"127.0.0.1:19090\"\nconsul = { addr = \"" + server.URL + "\" }\n"
	if err := os.WriteFile(e.config, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Run("serving", func(t *testing.T) {
		second := *e
		second.t = t
		second.run()
		if a := second.call("GET", "/v1/files", second.token("shop", "ada"), nil, nil, nil); a.status != http.StatusOK {
			t.Errorf("%d %s", a.status, a.body)
		}
		eventually(t, "the registration", func() bool { got := agent.list(); return len(got) == 1 && got[0] == "crate 127.0.0.1:19090" })
	})
	if got := agent.list(); len(got) != 0 {
		t.Errorf("still registered: %v", got)
	}
}

package crate

import (
	"context"
	"io"
	"testing"

	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf/conftest"
)

// No secret of the configuration shows in the log or in an error, whether it
// is right, malformed or of the wrong type.
func TestHidesSecrets(t *testing.T) {
	noVars := func(string) (string, bool) { return "", false }
	program, _ := Program(noVars)
	conftest.HidesSecrets(t, conftest.Secrets[Config]{
		Program: program,
		Encode:  toml.Marshal,
		Config: `
http.addr = "127.0.0.1:0"
grpc.addr = "127.0.0.1:0"
internal.addr = "127.0.0.1:0"
auth = { issuer = "https://ward.test", gateway_secrets = ["BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc="] }
database.url = "postgres://crate:hunter2@127.0.0.1:1/crate"
nats.url = "nats://nats:hunter2@127.0.0.1:1"
storage = { endpoint = "http://127.0.0.1:1", bucket = "files", access_key_id = "id", secret_access_key = "storage-secret" }
imgproxy = { url = "https://img.test", key = "00112233445566778899aabbccddeeff", salt = "ffeeddccbbaa99887766554433221100" }

[[apps]]
id = "shop"
keys = ["crate_sk_ABCDEFGHIJKLMNOPQRSTUVWXYZ"]
limits = { daily_uploads = 10, daily_bytes = 1000 }
webhook = { enabled = true, url = "https://user:hunter2@shop.test/hook", secrets = ["whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"] }

[[apps.purposes]]
name = "avatar"
uploaders = ["users"]
downloads = "app"
types = { "image/png" = 100 }
`,
		Run: func(ctx context.Context, args []string, out io.Writer) error {
			return Run(ctx, args, Options{Log: out, Lookup: noVars})
		},
	})
}

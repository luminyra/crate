# crate/sdk

What a Go backend uses [crate](https://github.com/luminyra/crate) with, without crate's server.

```sh
go get github.com/luminyra/crate/sdk/go
```

The package is named `crate`:

```go
import crate "github.com/luminyra/crate/sdk/go"
```

| To | Use |
|---|---|
| Call crate with one of the app's `crate_sk_` keys | `Dial(ClientConfig)`, `Connect(ClientConfig, rpc.ClientOptions)`, `Client.Files` for the raw API |
| Upload a file from an `io.Reader`, in parts when it is large | `Client.Upload(ctx, Upload, r)` |
| Get addresses to download from, and of variants of images | `Client.DownloadURL`, `Client.DownloadURLs` |
| Look a file up, list and delete files | `Client.File`, `Client.List`, `Client.Delete` |
| Count what a user, or the app, holds | `Client.Usage` |
| Receive events | `Events` with `Webhook` (HTTP, Standard Webhooks signatures) or `Events.Dove`, `NewConsumer`, `Subjects` (NATS). An app names itself in `Events.AppID`, and over NATS reads [the consumer made for it](https://github.com/luminyra/dove#let-an-app-read-its-own-events-alone) |

An empty `AppID` takes the events of every app and says nothing about it: over a webhook or a consumer that several apps share, always set it. With a wrong one every event is logged, acknowledged and dropped, and does not come again: compare it with the app's ID at ward.

The event types are in [`github.com/luminyra/crate/event`](../../event).

```go
client, err := crate.Dial(crate.ClientConfig{Address: "crate.internal:9090", Key: os.Getenv("CRATE_KEY")})
if err != nil {
	return err
}
f, err := client.Upload(ctx, crate.Upload{Uploader: userID, Purpose: "document", ContentType: "application/pdf"}, report)
if err != nil {
	return err
}
return save(ctx, f.GetKey()) // store the key, never an address
```

`Upload` needs the exact `Size`, or a reader that can seek, such as an `*os.File`, which tells it. It sends the file straight to the storage, which the backend must be able to reach. A part that fails is sent again; a small file from a reader that cannot seek is sent once. Parts go one after another, each held in memory, 16 MiB unless crate is configured otherwise. When `Upload` fails, it deletes what it began. `Client.Storage` sets the HTTP client for it.

`Connect` takes the options of [trans/rpc](https://github.com/luminyra/trans) instead of gRPC dial options: with a discoverer, `Address` may be `disc:///crate`, and [obs/oteltrans](https://github.com/luminyra/obs) `Client` adds tracing, a default deadline, retries of idempotent methods and a breaker.

```go
handler, err := crate.Webhook{
	Secrets: []string{os.Getenv("CRATE_WEBHOOK_SECRET")},
	Events: crate.Events{
		FileDeleted: func(ctx context.Context, m event.Message[event.FileDeletedData]) error {
			return forget(ctx, m.Data.Key)
		},
	},
}.Handler()
```

The same event may arrive twice with the same ID: drop one already handled. When a function fails, crate sends the event again; one that does not decode is logged and dropped, since no retry would help.

## License

[MIT](../../LICENSE)

## Browser uploads

The [`sdk/typescript/web`](../typescript/web) package provides `@luminyra/crate-upload` for browser and
Electron clients. It accepts an upload session from the application's API,
sends parts directly to their short-lived storage addresses, reports progress,
retries transient failures, supports cancellation and resume, and calls
`CompleteUpload`. It never carries a Crate service key or makes application
permission decisions.

## Operator API (`sdk/admin`)

`Admin` covers the console's apps, file oversight, user storage and audit. The server checks the operator's roles. Use `crate.Client.Files` and the original upload and download helpers with `crate_sk_` for one app's file operations. The server registers this service only when its console is configured. Use the operator's Ward access token for that console app.

Import the [admin subpackage](admin) in a trusted Go backend from a revision
that includes it. Keep credentials off the frontend. Dial once, share the
connection across requests and call `Close` at shutdown. Use `Connect` with
`rpc.ClientOptions` for service discovery (`disc:///crate`), custom TLS or
interceptors. TLS is on by default.

```go
import (
    "context"
    adminv1 "github.com/luminyra/crate/api/gen/go/crate/admin/v1"
    "github.com/luminyra/crate/sdk/go/admin"
)

func listApps(ctx context.Context, c *admin.Client, token string) (*adminv1.ListAppsResponse, error) {
    return c.Admin.ListApps(admin.AsOperator(ctx, token), &adminv1.ListAppsRequest{})
}
```

Create `c` with `admin.Dial(admin.ClientConfig{Address: "crate.example.org:9090"})`
and check the error. Pass a context with a deadline and the raw token without
`Bearer `. Calls replace outgoing authorization and remove delegated identities.
A missing or malformed credential returns `admin.ErrOperatorToken` locally.
The server authenticates the operator and enforces permissions. Use
`c.Admin.GetOperator` to read the caller's role before showing controls.

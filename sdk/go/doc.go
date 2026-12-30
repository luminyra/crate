// Package crate is what a Go backend needs to use crate, the file service:
//
//   - Dial calls crate's API with one of the app's keys: Upload a file from a
//     reader, get the addresses to download files from, list, look up, count
//     and delete them.
//   - Events receives what crate tells of, files completed and files deleted,
//     by webhook, through Webhook, or over NATS, through NewConsumer.
//
// The files of an app's users are uploaded and downloaded by the users' own
// clients, such as a web or mobile app, which call FileService with the user's
// ward access token over HTTP/JSON and need none of it.
//
// The package is named crate and its path ends in sdk, so import it by name:
//
//	import crate "github.com/luminyra/crate/sdk/go"
package crate

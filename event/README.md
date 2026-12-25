# crate/event

What [crate](https://github.com/luminyra/crate) tells other services of: the types, NATS subjects and JSON bodies of the events it publishes to NATS JetStream and posts to apps' webhooks.

```sh
go get github.com/luminyra/crate/event
```

| Type | When | Data |
|---|---|---|
| `file.completed` | A file was uploaded and can be downloaded | `FileCompletedData` |
| `file.deleted` | A completed file is gone, by its uploader, the backend, an operator of crate, the end of its retention or the deletion of its uploader | `FileDeletedData`, with a `Reason` |

The module depends on the standard library and dove's event envelope alone, so any service can decode crate's events without crate's gRPC contract. `TypeOf` tells what an event is, `Decode[event.FileDeletedData]` reads it, and their errors on a body that is not an event match `ErrMalformed`. The [SDK](../sdk) receives the events by webhook or with dove.

## License

[MIT](../LICENSE)

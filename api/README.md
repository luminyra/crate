# crate/api

The API of [crate](https://github.com/luminyra/crate): the protobuf definitions in [proto/crate/v1](proto/crate/v1) and their Go, gRPC and trans bindings in `gen/go/crate/v1`. `FileService` is for an app's signed-in users and machines, and `BackendService` for its backends. The events crate sends are in the module [crate/event](../event).

```sh
go get github.com/luminyra/crate/api
```

```go
import cratev1 "github.com/luminyra/crate/api/gen/go/crate/v1"
```

Go backends usually want the [sdk](../sdk) instead, which uses these types.

## License

[MIT](../LICENSE)

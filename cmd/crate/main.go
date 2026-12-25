// Command crate is the file service of the Luminyra platform.
//
//	crate -config crate.toml        serve
//	crate check -config crate.toml  validate the configuration and exit
//	crate key                       print a new key for an app's backend
//	crate user delete APP [ID...] [-yes] [-config crate.toml]
//	                              find the users whom ward deleted without crate
//	                              hearing of it, and with -yes delete what crate
//	                              keeps of them
//	crate version                   print the version
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/luminyra/crate/internal/crate"
	"github.com/luminyra/crate/internal/port/rpc"
	"github.com/luminyra/srv"
)

func main() {
	srv.Main(func(ctx context.Context) error { return run(ctx, os.Args[1:], os.Stdout, nil) })
}

func run(ctx context.Context, args []string, stdout io.Writer, lookup func(string) (string, bool)) error {
	command := ""
	if len(args) > 0 {
		command = args[0]
	}
	switch command {
	case "check":
		cfg, err := crate.Load(args[1:], lookup, stdout)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "configuration ok: %d apps\n", len(cfg.Apps))
		return err
	case "key":
		_, err := fmt.Fprintln(stdout, rpc.KeyPrefix+rand.Text())
		return err
	case "user":
		if len(args) < 2 || args[1] != "delete" {
			return srv.UsageError(errors.New("usage: crate user delete APP [ID...] [-yes] [-config crate.toml]"))
		}
		return crate.DeleteUsers(ctx, args[2:], crate.Options{Version: srv.Version(), Lookup: lookup}, stdout)
	case "version":
		_, err := fmt.Fprintln(stdout, srv.Version())
		return err
	}
	return crate.Run(ctx, args, crate.Options{Version: srv.Version(), Lookup: lookup})
}

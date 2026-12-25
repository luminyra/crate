// Command crate is the file service of the Luminyra platform.
//
//	crate -config crate.toml        serve
//	crate check -config crate.toml  validate the configuration and exit
//	crate import OLD.toml [-yes] [-config crate.toml]
//	                              move the apps of a configuration file from
//	                              before they were in the database into it, once
//	crate keygen                    print a new key for [secrets]
//	crate user delete APP [ID...] [-yes] [-config crate.toml]
//	                              find the users whom ward deleted without crate
//	                              hearing of it, and with -yes delete what crate
//	                              keeps of them
//	crate version                   print the version
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/luminyra/crate/internal/crate"
	"github.com/luminyra/seal/safe"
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
		if _, err := crate.Load(args[1:], lookup, stdout); err != nil {
			return err
		}
		_, err := fmt.Fprintln(stdout, "configuration ok")
		return err
	case "import":
		return crate.Import(ctx, args[1:], crate.Options{Version: srv.Version(), Lookup: lookup}, stdout)
	case "keygen":
		_, err := fmt.Fprintln(stdout, safe.GenerateKey())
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

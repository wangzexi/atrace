package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/wangzexi/atrace/server/auth"
	"github.com/wangzexi/atrace/server/core"
	"github.com/wangzexi/atrace/server/view"
)

func main() {
	if e := run(os.Args[1:], os.Stdout); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("subcommand required: serve or token create")
	}
	cmd := args[0]
	args = args[1:]
	if cmd == "token" {
		if len(args) == 0 || args[0] != "create" {
			return fmt.Errorf("expected token create")
		}
		args = args[1:]
	}
	f := flag.NewFlagSet(cmd, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	db := f.String("db", "", "token database")
	addr := f.String("addr", "127.0.0.1:8184", "address")
	noAuth := f.Bool("dev-no-auth", false, "let the core accept any request without a token, for local development")
	siteTitle := f.String("site-title", "atrace", "web page title")
	siteFooter := f.String("site-footer", "", "trusted HTML for the web page footer")
	webDir := f.String("web-dir", "../client/web/build", "frontend build directory")
	coreDir := f.String("core-dir", "", "directory of the core (docs/core.md)")
	scope := f.String("scope", "admin", "scope of the new token")
	if e := f.Parse(args); e != nil {
		return e
	}
	tokens, e := auth.Open(*db)
	if e != nil {
		return e
	}
	defer tokens.Close()
	switch cmd {
	case "serve":
		if *coreDir == "" {
			return fmt.Errorf("--core-dir is required")
		}
		c, e := core.Open(*coreDir)
		if e != nil {
			return e
		}
		defer c.Close()
		mux := http.NewServeMux()
		c.Register(mux, scopeOf(tokens, *noAuth))
		v, e := view.New(view.Options{Core: c, Dir: filepath.Join(*coreDir, "view"), WebDir: *webDir, Title: *siteTitle, Footer: *siteFooter, Auth: tokens.Scope})
		if e != nil {
			return e
		}
		defer v.Close()
		v.Register(mux)
		return http.ListenAndServe(*addr, mux)
	case "token":
		v, e := tokens.Create(*scope)
		if e == nil {
			_, e = fmt.Fprintln(out, v)
		}
		return e
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
}

// scopeOf reads the scope of a request's token; tokens belong to the server, not to the core.
func scopeOf(t *auth.Tokens, noAuth bool) core.Scope {
	return func(r *http.Request) (string, error) {
		if noAuth {
			return "admin", nil
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			return "", errors.New("no token")
		}
		return t.Scope(token)
	}
}

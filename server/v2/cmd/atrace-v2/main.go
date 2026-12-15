package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/wangzexi/atrace/server/v2/api"
	"github.com/wangzexi/atrace/server/v2/migrate"
	"github.com/wangzexi/atrace/server/v2/publish"
	"github.com/wangzexi/atrace/server/v2/store"
	"github.com/wangzexi/atrace/server/v2/syncer"
)

func main() {
	if e := run(context.Background(), os.Args[1:], os.Stdout); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("subcommand required")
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
	db := f.String("db", "", "database")
	blobs := f.String("blobs", "", "blobs")
	addr := f.String("addr", "127.0.0.1:8184", "address")
	noAuth := f.Bool("dev-no-auth", false, "disable authentication for local development")
	publicOut := f.String("public-out", "", "public output")
	siteTitle := f.String("site-title", "Atrace", "web page title")
	siteFooter := f.String("site-footer", "", "trusted HTML for the web page footer")
	webDir := f.String("web-dir", "../client/web/build", "frontend build directory")
	rawDir := f.String("raw-dir", "", "raw observation sidecar")
	scope := f.String("scope", "admin", "scope")
	from := f.String("from", "", "v1 database")
	files := f.String("files", "", "v1 files")
	dir := f.String("dir", "", "sessions")
	source := f.String("source", "", "source")
	device := f.String("device", "", "device the sessions come from, shown with them")
	server := f.String("server", "", "server")
	token := f.String("token", "", "token")
	outDir := f.String("out", "", "output")
	entry := f.Int64("entry", 0, "entry")
	container := f.Int64("container", 0, "container")
	alias := f.String("alias", "", "alias")
	to := f.String("to", "", "backup")
	if e := f.Parse(args); e != nil {
		return e
	}
	rest := f.Args()
	if cmd == "sync-codex" || cmd == "sync-pi" {
		if *dir == "" {
			home, e := os.UserHomeDir()
			if e != nil {
				return e
			}
			if cmd == "sync-codex" {
				*dir = filepath.Join(home, ".codex", "sessions")
			} else {
				*dir = filepath.Join(home, ".pi", "agent", "sessions")
			}
		}
		if *server != "" || *token != "" {
			if *server == "" || *token == "" || *db != "" || *blobs != "" {
				return fmt.Errorf("specify server and token or db and blobs")
			}
			if cmd == "sync-codex" {
				return syncer.SyncCodexHTTP(ctx, *dir, *source, *device, *server, *token)
			}
			return syncer.SyncPiHTTP(ctx, *dir, *source, *device, *server, *token)
		}
	}
	s, e := store.Open(*db, *blobs)
	if e != nil {
		return e
	}
	defer s.Close()
	switch cmd {
	case "serve":
		mux := http.NewServeMux()
		mux.Handle("/v1/", api.NewHandlerWithRaw(s, *publicOut, *noAuth, *rawDir))
		if *publicOut != "" {
			mux.Handle("/public/", http.StripPrefix("/public/", http.FileServer(http.Dir(*publicOut))))
		}
		api.RegisterWebUI(mux, s, *webDir, *publicOut, *noAuth, api.SiteConfig{File: *db + ".site.json", Title: *siteTitle, Footer: *siteFooter})
		return http.ListenAndServe(*addr, mux)
	case "token":
		v, e := s.CreateToken(*scope)
		if e == nil {
			_, e = fmt.Fprintln(out, v)
		}
		return e
	case "migrate-v1":
		v, e := migrate.MigrateV1WithRaw(ctx, *from, *files, *rawDir, s)
		if e == nil {
			e = json.NewEncoder(out).Encode(v)
		}
		return e
	case "sync-codex":
		return syncer.SyncCodexToStore(ctx, *dir, *source, *device, s)
	case "sync-pi":
		return syncer.SyncPiToStore(ctx, *dir, *source, *device, s)
	case "backup":
		return s.Backup(ctx, *to)
	case "publish":
		if *outDir == "" {
			return fmt.Errorf("out required")
		}
		if *entry > 0 && *container > 0 {
			return fmt.Errorf("specify at most one target")
		}
		if *entry > 0 {
			_, e = s.PublishEntry(ctx, *entry, *alias)
		} else if *container > 0 {
			_, e = s.PublishContainer(ctx, *container, *alias)
		}
		if e != nil {
			return e
		}
		return publish.ExportStatic(ctx, s, *outDir)
	case "sh":
		if len(rest) == 0 {
			return fmt.Errorf("shell command required")
		}
		var v any
		switch rest[0] {
		case "ls":
			v, e = s.ListContainers(ctx, *scope, "", 1000)
		case "cat":
			if len(rest) < 2 || len(rest) > 3 {
				return fmt.Errorf("cat requires container id [--branches]")
			}
			id, er := strconv.ParseInt(rest[1], 10, 64)
			if er != nil {
				return er
			}
			branches := len(rest) == 3 && rest[2] == "--branches"
			if len(rest) == 3 && !branches {
				return fmt.Errorf("unknown option")
			}
			v, e = s.ReadContainerEntries(ctx, *scope, id, branches)
		case "grep":
			if len(rest) != 2 {
				return fmt.Errorf("grep requires query")
			}
			v, e = s.Search(ctx, *scope, rest[1], 1000)
		default:
			return fmt.Errorf("unknown shell command")
		}
		if e != nil {
			return e
		}
		return json.NewEncoder(out).Encode(v)
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
}

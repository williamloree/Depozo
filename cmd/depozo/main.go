// Depozo is a minimal private Git forge: the server and its command line in one program.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/williamloree/depozo/internal/backup"
	"github.com/williamloree/depozo/internal/ci"
	"github.com/williamloree/depozo/internal/client"
	"github.com/williamloree/depozo/internal/server"
	"github.com/williamloree/depozo/internal/store"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	args := os.Args[1:]
	var err error
	switch first(args) {
	case "serve":
		err = serve(ctx, args[1:])
	case "restore":
		err = restore(args[1:])
	case "reset-password":
		err = resetPassword(args[1:])
	case "replace": // the second half of an update, see ci.Replace
		if len(args) == 3 {
			err = ci.Replace(ctx, ci.NewDocker(), dataDir(), args[1], args[2], os.Stdout)
		}
	case "version", "--version":
		fmt.Println("depozo", version)
	default:
		os.Exit(client.Main(ctx, args, version))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "depozo:", err)
		os.Exit(1)
	}
}

func first(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

func dataDir() string {
	if d := os.Getenv("DEPOZO_DATA"); d != "" {
		return d
	}
	return "/data"
}

func releases() string {
	if u := os.Getenv("DEPOZO_RELEASES"); u != "" {
		return u
	}
	return "https://api.github.com/repos/williamloree/Depozo/releases/latest"
}

func serve(ctx context.Context, args []string) error {
	conf := server.Config{Data: dataDir(), URL: os.Getenv("DEPOZO_URL"), PagesDomain: os.Getenv("DEPOZO_PAGES_DOMAIN"), AppsURL: os.Getenv("DEPOZO_APPS"), Releases: releases(), TLS: os.Getenv("DEPOZO_TLS") == "auto", Addr: ":8080", Version: version}
	demo := first(args) == "--demo"
	if demo {
		dir, err := os.MkdirTemp("", "depozo-demo-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		conf = server.Config{Data: dir, URL: "http://localhost:8080", PagesDomain: "pages.localhost", Addr: "127.0.0.1:8080", Version: version}
	}
	s, err := server.New(conf)
	if err != nil {
		return err
	}
	if demo {
		if err := seed(ctx, s); err != nil {
			return err
		}
		fmt.Println("Demo on http://localhost:8080 (name: camille, password: demo-demo-demo). Everything is deleted when you stop it.")
	}
	if u := s.SetupURL(); u != "" {
		fmt.Printf("\n  Create the owner account:\n  %s\n\n", u)
	}
	fmt.Println("Depozo", version, "is ready on", s.URL)
	return s.Serve(ctx)
}

func restore(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: depozo restore <file.tar.gz> (- reads from stdin)")
	}
	f := os.Stdin
	if args[0] != "-" {
		var err error
		if f, err = os.Open(args[0]); err != nil {
			return err
		}
		defer f.Close()
	}
	if err := backup.Restore(f, dataDir()); err != nil {
		return err
	}
	fmt.Println("Restored into", dataDir())
	return nil
}

func resetPassword(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: depozo reset-password <name>")
	}
	file := filepath.Join(dataDir(), "depozo.db")
	if _, err := os.Stat(file); err != nil {
		return err // never create an empty database by mistake
	}
	db, err := store.Open(file)
	if err != nil {
		return err
	}
	defer db.Close()
	pw, err := server.ResetPassword(db, args[0])
	if err != nil {
		return err
	}
	fmt.Println("New password:", pw)
	return nil
}

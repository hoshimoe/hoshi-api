package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/hoshimoe/hoshi-api/internal/app"
	"github.com/hoshimoe/hoshi-api/internal/config"
	"github.com/hoshimoe/hoshi-api/internal/media"
	"github.com/hoshimoe/hoshi-api/internal/pki"
)

// version is injected at build time via .hoshi-build.yaml (-X main.version=...).
var version = "v1.0.0-dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "hoshi-api: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return runServe(args)
	}
	switch args[0] {
	case "serve":
		return runServe(args[1:])
	case "pki":
		return runPKI(args[1:])
	case "catalog":
		return runCatalog(args[1:])
	case "version", "-v", "--version":
		fmt.Println(version)
		return nil
	case "help", "-h", "--help":
		printUsage()
		return nil
	default:
		printUsage()
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func printUsage() {
	fmt.Print(`hoshi-api — Modular Open API Server (Single Static Binary)

Usage:
  hoshi-api [serve] -config <path> [-listen <addr>]
  hoshi-api pki init-ca [-out ./certs] [-cn hoshi-api-ca] [-days 3650]
  hoshi-api pki issue -ca-dir ./certs -role <hub|edge> -name <node_id> [-san dns:...,ip:...] [-out ./certs]
  hoshi-api catalog convert -kind <image|music> -in <legacy.json> -out <catalog.json> [-strip-prefix <url>]
  hoshi-api catalog scan -dir <local_dir> -out <catalog.json> [-exts jpg,png,webp]
  hoshi-api version
`)
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	defaultCfg := os.Getenv("HOSHI_CONFIG")
	if defaultCfg == "" {
		defaultCfg = "config.yaml"
	}
	cfgPath := fs.String("config", defaultCfg, "path to YAML config file")
	listenOverride := fs.String("listen", os.Getenv("HOSHI_LISTEN"), "override server.listen address")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, baseDir, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	if strings.TrimSpace(*listenOverride) != "" {
		cfg.Server.Listen = strings.TrimSpace(*listenOverride)
	}

	reg, err := registerModules()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv, err := app.New(ctx, cfg, baseDir, version, reg)
	if err != nil {
		return err
	}
	return srv.Start(ctx)
}

func runPKI(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: hoshi-api pki <init-ca|issue> [flags]")
	}
	switch args[0] {
	case "init-ca":
		fs := flag.NewFlagSet("pki init-ca", flag.ContinueOnError)
		outDir := fs.String("out", "./certs", "output directory for ca.crt and ca.key")
		cn := fs.String("cn", "hoshi-api-cluster-ca", "CA common name")
		days := fs.Int("days", 3650, "certificate validity in days")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		certPath, keyPath, err := pki.InitCA(*outDir, *cn, *days)
		if err != nil {
			return err
		}
		fmt.Printf("CA generated:\n  cert: %s\n  key:  %s\n", certPath, keyPath)
		return nil

	case "issue":
		fs := flag.NewFlagSet("pki issue", flag.ContinueOnError)
		caDir := fs.String("ca-dir", "./certs", "directory containing ca.crt and ca.key")
		outDir := fs.String("out", "./certs", "output directory for issued leaf cert/key")
		role := fs.String("role", "", "certificate role: hub or edge")
		name := fs.String("name", "", "node identifier (used as certificate CN)")
		sanCSV := fs.String("san", "", "comma-separated SANs, e.g. dns:hub.example.com,ip:10.0.0.1")
		days := fs.Int("days", 825, "certificate validity in days")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		var sans []string
		for _, part := range strings.Split(*sanCSV, ",") {
			if p := strings.TrimSpace(part); p != "" {
				sans = append(sans, p)
			}
		}
		certPath, keyPath, err := pki.Issue(*caDir, *outDir, *role, *name, sans, *days)
		if err != nil {
			return err
		}
		fmt.Printf("Issued %s certificate for %q:\n  cert: %s\n  key:  %s\n", *role, *name, certPath, keyPath)
		return nil

	default:
		return fmt.Errorf("unknown pki subcommand %q (want init-ca or issue)", args[0])
	}
}

func runCatalog(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: hoshi-api catalog <convert|scan> [flags]")
	}
	switch args[0] {
	case "convert":
		fs := flag.NewFlagSet("catalog convert", flag.ContinueOnError)
		kind := fs.String("kind", "", "legacy manifest kind: image or music")
		inFile := fs.String("in", "", "input legacy JSON file")
		outFile := fs.String("out", "", "output unified v1 catalog JSON file")
		stripPrefix := fs.String("strip-prefix", "", "optional URL prefix to strip from paths")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *inFile == "" || *outFile == "" {
			return fmt.Errorf("-in and -out are required")
		}
		var (
			n   int
			err error
		)
		switch strings.ToLower(strings.TrimSpace(*kind)) {
		case "image":
			n, err = media.ConvertLegacyImages(*inFile, *outFile, *stripPrefix)
		case "music":
			n, err = media.ConvertLegacyMusic(*inFile, *outFile, *stripPrefix)
		default:
			return fmt.Errorf("-kind must be image or music")
		}
		if err != nil {
			return err
		}
		fmt.Printf("Converted %d %s items -> %s\n", n, *kind, *outFile)
		return nil

	case "scan":
		fs := flag.NewFlagSet("catalog scan", flag.ContinueOnError)
		dir := fs.String("dir", "", "local media directory to scan")
		outFile := fs.String("out", "", "output unified v1 catalog JSON file")
		extsCSV := fs.String("exts", "", "comma-separated allowed extensions (empty = all)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *dir == "" || *outFile == "" {
			return fmt.Errorf("-dir and -out are required")
		}
		var exts []string
		for _, p := range strings.Split(*extsCSV, ",") {
			if s := strings.TrimSpace(p); s != "" {
				exts = append(exts, s)
			}
		}
		n, err := media.ScanLocalDir(*dir, *outFile, exts)
		if err != nil {
			return err
		}
		fmt.Printf("Scanned %d files from %s -> %s\n", n, *dir, *outFile)
		return nil

	default:
		return fmt.Errorf("unknown catalog subcommand %q (want convert or scan)", args[0])
	}
}

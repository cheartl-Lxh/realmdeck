package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/cheartl-Lxh/realmdeck/adapters/minecraft"
	"github.com/cheartl-Lxh/realmdeck/adapters/sevendtd"
	"github.com/cheartl-Lxh/realmdeck/adapters/tmodloader"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
	"github.com/cheartl-Lxh/realmdeck/internal/server"
	"github.com/cheartl-Lxh/realmdeck/web"
)

const version = "0.6.0-m3"

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "realmdeck: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, stdout io.Writer) error {
	global := flag.NewFlagSet("realmdeck", flag.ContinueOnError)
	global.SetOutput(stdout)
	dataDir := global.String("data-dir", "./data", "RealmDeck data root directory")
	if err := global.Parse(args); err != nil {
		return err
	}
	rest := global.Args()
	if len(rest) == 0 {
		return fmt.Errorf("subcommand required: init-admin | status | check-region | serve")
	}

	sub, subArgs := rest[0], rest[1:]
	switch sub {
	case "init-admin":
		return cmdInitAdmin(*dataDir, subArgs, stdin, stdout)
	case "status":
		return cmdStatus(*dataDir, stdout)
	case "check-region":
		return cmdCheckRegion(subArgs, stdout)
	case "serve":
		return cmdServe(*dataDir, subArgs, stdout)
	default:
		return fmt.Errorf("unknown subcommand %q", sub)
	}
}

func openStore(dataDir string) (*db.Store, error) {
	return db.Open(filepath.Join(dataDir, "state.db"))
}

func cmdInitAdmin(dataDir string, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("init-admin", flag.ContinueOnError)
	username := fs.String("username", "admin", "admin username")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*username) == "" {
		return fmt.Errorf("username cannot be empty")
	}

	// Read password from stdin rather than CLI flags to avoid leaking in process lists.
	reader := bufio.NewReader(stdin)
	line, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return fmt.Errorf("read password from stdin: %w", err)
	}
	pw := strings.TrimRight(line, "\r\n")
	if len(pw) < 8 {
		return fmt.Errorf("password must be at least 8 characters")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	st, err := openStore(dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	if err := st.UpsertUser(*username, string(hash), "admin"); err != nil {
		return err
	}
	_ = st.AppendAudit(db.AuditEntry{
		Actor:         *username,
		Role:          "admin",
		Action:        "init_admin",
		Target:        *username,
		ParamsSummary: "via=cli",
		Result:        "ok",
	})
	_, err = fmt.Fprintf(stdout, "admin user %q initialized\n", *username)
	return err
}

func cmdStatus(dataDir string, stdout io.Writer) error {
	st, err := openStore(dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	recovered, err := st.RecoverInterruptedJobs()
	if err != nil {
		return err
	}
	sum, err := st.Summary()
	if err != nil {
		return err
	}
	mode, _ := st.JournalMode()
	_, err = fmt.Fprintf(stdout,
		"version=%s db=%s journal=%s instances=%d users=%d interrupted_jobs=%d recovered_now=%d audits=%d\n",
		version, filepath.Join(dataDir, "state.db"), mode,
		sum.InstanceCount, sum.UserCount, sum.InterruptedJobs, recovered, sum.AuditCount,
	)
	return err
}

func cmdCheckRegion(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("check-region", flag.ContinueOnError)
	repair := fs.Bool("repair", false, "apply restore/L1 repair instead of read-only check")
	earlyDir := fs.String("early-dir", "", "directory containing *.early.bak snapshots")
	quarantineDir := fs.String("quarantine-dir", "", "directory to store broken backups and error_backup_* files")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: check-region [flags] <region-dir>")
	}
	regionDir := fs.Arg(0)

	if *repair && *quarantineDir == "" {
		return fmt.Errorf("--quarantine-dir is required when --repair is enabled")
	}

	reports, err := sevendtd.InspectRegionDir(regionDir)
	if err != nil {
		return err
	}
	if *repair {
		moved, err := sevendtd.QuarantineErrorBackups(regionDir, *quarantineDir)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "quarantined error_backup_* count=%d\n", moved)
	}

	bad := 0
	for _, rep := range reports {
		if rep.Healthy() {
			_, _ = fmt.Fprintf(stdout, "OK %s size=%d chunks=%d\n", rep.Name, rep.Size, rep.ValidChunks)
			continue
		}
		bad++
		if !*repair {
			_, _ = fmt.Fprintf(stdout, "BAD %s magic_ok=%t aligned=%t bad_slots=%d\n", rep.Name, rep.MagicOK, rep.SizeAligned, len(rep.BadSlots))
			continue
		}
		res, err := sevendtd.RepairRegion(rep.Path, *earlyDir, *quarantineDir, time.Now())
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "REPAIR %s action=%s backup=%s\n", rep.Name, res.Action, res.BackupPath)
	}
	_, _ = fmt.Fprintf(stdout, "checked=%d bad=%d repair=%t\n", len(reports), bad, *repair)
	return nil
}

func ValidateBindAddr(addr string, allowLAN bool) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", addr, err)
	}
	if allowLAN {
		return nil
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("refusing to bind non-loopback address %q without --allow-lan", addr)
	}
	return nil
}

func cmdServe(dataDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:18080", "HTTP listen address")
	allowLAN := fs.Bool("allow-lan", false, "explicitly allow binding non-loopback interface")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := ValidateBindAddr(*listen, *allowLAN); err != nil {
		return err
	}
	st, err := openStore(dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	_, _ = st.RecoverInterruptedJobs()

	if *allowLAN {
		_, _ = fmt.Fprintf(stdout, "WARNING: binding %s beyond loopback; do NOT expose management port to the public internet\n", *listen)
	}
	_, _ = fmt.Fprintf(stdout, "RealmDeck %s listening on http://%s\n", version, *listen)
	api := server.New(dataDir, *listen, version, st, sevendtd.NewAdapter(), tmodloader.NewAdapter(), minecraft.NewAdapter())
	api.UIFS = web.DistFS()
	srv := &http.Server{
		Addr:              *listen,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		api.Shutdown(ctx)
		_ = srv.Shutdown(ctx)
	}()
	err = srv.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

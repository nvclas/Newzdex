// Newzdex is a Usenet indexer. It reads headers from a news server, combines them into releases
// and makes them searchable through a web interface and an API.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // so that the variable TZ works without system data as well

	"newzdex/internal/metadata"
	"newzdex/internal/scan"
	"newzdex/internal/server"
	"newzdex/internal/store"
)

const usage = `Usage:
  newzdex                         start the indexer
  newzdex reset-password NAME     set a new password if nobody can sign in any more
  newzdex healthcheck             checks whether the indexer is running (for Docker)

Environment variables:
  LISTEN           address of the web interface (default: :8080)
  DATABASE_URL     postgres://name:password@host/database
  PGHOST, PGUSER, PGPASSWORD, PGDATABASE, PGSSLMODE   one by one instead of DATABASE_URL`

func main() {
	log.SetFlags(log.Ldate | log.Ltime)
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(args []string) error {
	database := os.Getenv("DATABASE_URL")
	listen := env("LISTEN", ":8080")
	switch {
	case len(args) == 0:
		return serve(database, listen)
	case len(args) == 1 && args[0] == "healthcheck":
		return healthcheck(listen)
	case len(args) == 2 && args[0] == "reset-password":
		return resetPassword(database, args[1])
	}
	fmt.Println(usage)
	return nil
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func serve(database, listen string) error {
	db, err := store.Open(database)
	if err != nil {
		return err
	}
	defer db.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	titles := metadata.New(db)
	scanner := scan.New(db, titles)
	scanned := make(chan struct{})
	go func() {
		defer close(scanned)
		scanner.Run(ctx)
	}()

	go obeySignals(ctx, scanner)

	web := &http.Server{
		Addr: listen, Handler: server.New(db, scanner, titles).Handler(),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute,
	}
	go func() {
		<-ctx.Done()
		deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		web.Shutdown(deadline)
	}()

	log.Printf("Web interface: http://localhost%s", listen[strings.LastIndexByte(listen, ':'):])
	if err := web.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	select {
	case <-scanned:
	case <-time.After(5 * time.Second): // batches are transactions, so stopping does no harm
	}
	return nil
}

// obeySignals pauses backfill and checks with SIGUSR1 and resumes them with SIGUSR2,
// for everything that is easier to control by signal than through the API.
func obeySignals(ctx context.Context, scanner *scan.Scanner) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGUSR1, syscall.SIGUSR2)
	for {
		select {
		case received := <-signals:
			for _, name := range []string{scan.Backfill, scan.Check} {
				if received == syscall.SIGUSR1 {
					scanner.Pause(name, 0)
				} else {
					scanner.Resume(name)
				}
			}
			log.Printf("Signal %v: backfill and checks %s", received, map[bool]string{true: "paused", false: "resumed"}[received == syscall.SIGUSR1])
		case <-ctx.Done():
			return
		}
	}
}

func healthcheck(listen string) error {
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 5 * time.Second}
	response, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New(response.Status)
	}
	return nil
}

func resetPassword(database, name string) error {
	fmt.Print("New password: ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return errors.New("no password entered")
	}
	db, err := store.Open(database)
	if err != nil {
		return err
	}
	defer db.Close()
	locked := !db.Settings().OIDC.PasswordLogin
	if err := db.ResetPassword(name, strings.TrimRight(line, "\r\n")); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	fmt.Println("Password set.")
	if locked { // the running indexer reads its settings only at the start
		fmt.Println("Signing in with a password was switched off. Restart the indexer now to make it possible again: docker compose restart indexer")
	}
	return nil
}

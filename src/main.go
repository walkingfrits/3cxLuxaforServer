package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/frits/3cxluxafor/api"
	"github.com/frits/3cxluxafor/services"
	"github.com/jackc/pgx/v5/pgxpool"
)

func mustEnv(k string) string {
	v := os.Getenv(k)
	if v == "" {
		log.Fatalf("environment variable %s is required", k)
	}
	return v
}

func main() {
	dsn := mustEnv("DATABASE_URL")
	admin := mustEnv("ADMIN_TOKEN")
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	frontend := os.Getenv("FRONTEND_DIR")
	if frontend == "" {
		frontend = "./frontend"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		log.Fatal(err)
	}
	if err := pool.Ping(ctx); err != nil {
		log.Fatal(err)
	}

	store := &services.PgStore{Pool: pool}
	lamp := services.NewLampClient()
	startPoller(store, lamp)

	srv := &api.Server{Store: store, Lamp: lamp, AdminToken: admin}
	log.Printf("listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, srv.Routes(frontend)))
}

// startPoller starts the 3CX presence poller when THREECX_URL is set.
func startPoller(store services.Store, lamp services.Applier) {
	base := os.Getenv("THREECX_URL")
	if base == "" {
		log.Print("THREECX_URL niet gezet: alleen de webhook is actief")
		return
	}
	tx := services.NewThreeCX(base, mustEnv("THREECX_CLIENT_ID"), mustEnv("THREECX_CLIENT_SECRET"))
	interval := 5 * time.Second
	if v := os.Getenv("THREECX_POLL_INTERVAL"); v != "" {
		secs, err := strconv.Atoi(v)
		if err != nil || secs < 1 {
			log.Fatal("THREECX_POLL_INTERVAL moet een geheel aantal seconden zijn")
		}
		interval = time.Duration(secs) * time.Second
	}
	refresh := 235 * time.Minute
	if v := os.Getenv("THREECX_LAMP_REFRESH_MINUTES"); v != "" {
		mins, err := strconv.Atoi(v)
		if err != nil || mins < 0 {
			log.Fatal("THREECX_LAMP_REFRESH_MINUTES moet een geheel aantal minuten zijn (0 = uit)")
		}
		refresh = time.Duration(mins) * time.Minute
	}
	custom := map[string]string{
		strings.ToLower(envOr("THREECX_PROFILE_LUNCH", "Custom 1")): "lunch",
		strings.ToLower(envOr("THREECX_PROFILE_VISIT", "Custom 2")): "visit",
	}
	p := &services.Poller{TX: tx, Store: store, Lamp: lamp, Interval: interval, Custom: custom, RefreshEvery: refresh, ResetPause: time.Second}
	go p.Run(context.Background())
	log.Printf("3CX-poller actief (%s, elke %s)", base, interval)
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

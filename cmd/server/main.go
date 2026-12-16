// Command server runs the gatherings web application: OIDC sign-in backed
// by PostgreSQL or SQLite (DATABASE_DRIVER), configured through a .env file
// in the working directory (which wins over process environment variables)
// or environment variables alone (see .env.example).
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	// Embed the IANA zone database: gatherings' schedules name their own
	// timezone (Asia/Taipei, Europe/London, …), so resolving a zone must not
	// depend on the tzdata the runtime image happens to ship.
	_ "time/tzdata"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gatherings/internal/auth"
	"gatherings/internal/config"
	"gatherings/internal/database"
	"gatherings/internal/gatherings"
	"gatherings/internal/health"
	"gatherings/internal/model"
	"gatherings/internal/session"
	"gatherings/internal/web"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// Cancelled by Ctrl-C; also bounds the startup network calls.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := database.Open(cfg.DatabaseDriver, cfg.DatabaseURL, &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return fmt.Errorf("connect %s database: %w", cfg.DatabaseDriver, err)
	}
	if err := db.AutoMigrate(&model.Account{}, &model.OIDCIdentity{}, &model.Gathering{}, &model.Table{}, &model.GuestGroup{}, &model.Guest{}, &model.GuestGroupMember{}, &model.CheckinKey{}, &model.Gift{}, &model.Prize{}, &model.Winner{}, &model.File{}, &model.GatheringImage{}); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}

	// The local password account is the offline way in, so it must exist
	// before anything that needs the network.
	if err := auth.SeedLocalAccount(db, auth.DefaultLocalLoginPassword); err != nil {
		return fmt.Errorf("seed local account: %w", err)
	}

	// OIDC discovery needs both configuration and the network. Running
	// without either is a supported mode (no network, local use): SSO is
	// then unavailable and sign-in goes through /local-login. An empty
	// issuer means OIDC_* was left out entirely.
	var provider *auth.Provider
	if cfg.OIDCIssuer == "" {
		log.Printf("OIDC not configured, SSO sign-in disabled (use /local-login)")
	} else if provider, err = auth.NewProvider(ctx, cfg.OIDCIssuer, cfg.OIDCClientID, cfg.OIDCSecret, cfg.OIDCRedirectURL); err != nil {
		log.Printf("WARNING: OIDC provider unavailable, SSO sign-in disabled (use /local-login): %v", err)
	}
	render, err := web.NewRenderer()
	if err != nil {
		return err
	}

	mux := http.NewServeMux()
	sessions := session.New(cfg.JWTSecret)
	auth.NewHandler(provider, db, sessions, render).Register(mux)
	gatherings.NewHandler(db, sessions, render).Register(mux)
	// The React front end's hashed assets and favicon; the page routes
	// themselves are served by the handlers above.
	web.RegisterSPAAssets(mux)
	// Kubernetes probes: /healthz is liveness (the process is up) and
	// /readyz is readiness (the database answers a ping). They must be
	// registered on this mux so they bypass the sign-in gate.
	health.NewHandler(db).Register(mux)

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("gatherings listening on http://localhost:%d", cfg.Port)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

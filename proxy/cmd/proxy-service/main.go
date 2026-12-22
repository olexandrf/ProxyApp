// Command proxy-service hands out residential proxy sessions to scraping workers.
// See docs/FLOW.md.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"serpapi/proxy/internal"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel()}))
	if err := internal.LoadDotenv(".env"); err != nil {
		log.Error("reading .env", "error", err)
		os.Exit(1)
	}
	cfg, err := internal.LoadConfig()
	if err != nil {
		log.Error("bad configuration", "error", err)
		os.Exit(1)
	}

	clk := internal.RealClock{}
	urls := internal.ProxyURLBuilder{
		Gateway: cfg.Gateway, User: cfg.User, Pass: cfg.Pass,
		SessionTemplate: cfg.UsernameTemplate, RotatingTemplate: cfg.RotatingTemplate,
		LifetimeMin: cfg.SessionLifetimeMin,
	}
	checker := internal.NewChecker(internal.DefaultHealthConfig(cfg.HealthWindow))
	mgr := internal.NewManager(internal.PoolConfig{
		AllowedCountries: cfg.AllowedCountries,
		LifetimeMin:      cfg.SessionLifetimeMin,
		MaxAge:           cfg.SessionMaxAge,
		MaxUses:          cfg.SessionMaxUses,
		SafetyMargin:     cfg.SafetyMargin,
		MinUsefulLife:    cfg.MinUsefulLife,
		MinReuseInterval: cfg.MinReuseInterval,
		LeaseTTLDefault:  cfg.LeaseTTLDefault,
		MaxStrikes:       cfg.MaxStrikes,
		PoolMax:          cfg.PoolMaxPerCountry,
		Policy: internal.Policy{
			CooldownProxyError: cfg.CooldownProxyError,
			CooldownTimeout:    cfg.CooldownTimeout,
			CooldownCaptcha:    cfg.CooldownCaptcha,
			IPPenaltyCaptcha:   cfg.IPPenaltyCaptcha,
			Jitter:             0.2,
		},
	}, clk, urls, checker)
	mgr.SetLogger(log)

	svc := &internal.Service{
		Manager: mgr, Health: checker,
		Prober: internal.HTTPProber{EchoURL: cfg.EchoURL, Timeout: cfg.ProbeTimeout},
		URLs:   urls,
		Clock:  clk, Log: log, HealthCountry: cfg.HealthCountry,
	}
	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           (&internal.Server{Manager: mgr, Health: checker, Log: log}).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go svc.Run(ctx)
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutCtx)
	}()

	log.Info("proxy-service listening", "addr", cfg.ListenAddr, "gateway", cfg.Gateway,
		"gateway_probe", "every 1m, after failures, every 30s while down",
		"sample_proxy", internal.Redact(urls.SessionURL(cfg.AllowedCountries[0], "example")))
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("server", "error", err)
		os.Exit(1)
	}
}

// logLevel reads LOG_LEVEL (debug, info, warn, error); info by default.
func logLevel() slog.Level {
	var level slog.Level
	if err := level.UnmarshalText([]byte(os.Getenv("LOG_LEVEL"))); err != nil {
		return slog.LevelInfo
	}
	return level
}

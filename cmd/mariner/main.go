package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/brennoo/mariner/internal/config"
	"github.com/brennoo/mariner/internal/git"
	"github.com/brennoo/mariner/internal/git/github"
	"github.com/brennoo/mariner/internal/locking"
	"github.com/brennoo/mariner/internal/logging"
	"github.com/brennoo/mariner/internal/webhook"
)

func main() {
	defaultConfigPath := cmp.Or(os.Getenv("MARINER_CONFIG"), "configs/config.yaml")
	configPath := flag.String("config", defaultConfigPath, "Path to server configuration file")
	flag.Parse()

	cfg, err := config.LoadConfig(*configPath)
	if err != nil {
		log.Fatalf("Failed to load configuration: %v", err)
	}

	logger := logging.NewLogger(cfg.Logging.Level, logging.LogFormat(cfg.Logging.Format))
	logger.Info("Starting Mariner GitHub App")

	lockManager, err := locking.NewBoltLockManager(cfg.Locking.DBPath)
	if err != nil {
		logger.Fatalf("Failed to initialize lock manager", err)
	}
	defer func() {
		if cerr := lockManager.Close(); cerr != nil {
			logger.Errorf("Failed to close lock manager", cerr)
		}
	}()

	logger.Infof("Lock manager initialized", map[string]any{
		"db_path": cfg.Locking.DBPath,
	})

	gitClient, err := github.NewClient(cfg.GitHub.AppID, cfg.GitHub.PrivateKeyPath)
	if err != nil {
		logger.Fatalf("Failed to create GitHub client", err)
	}
	gitClient.InstallationID = cfg.GitHub.InstallationID
	gitClient.MaxCommentsPerCommand = cfg.GitHub.MaxCommentsPerCommand

	logger.Infof("GitHub client initialized", map[string]any{
		"app_id": cfg.GitHub.AppID,
	})

	actions := webhook.NewActions(cfg, gitClient, lockManager, logger)
	getPermission := func(ctx context.Context, repo, user string) (string, error) {
		owner, name, ok := strings.Cut(repo, "/")
		if !ok || owner == "" || name == "" {
			return "", nil
		}
		perm, err := gitClient.GetPermissionLevel(
			ctx,
			git.Repo{Owner: owner, Name: name},
			git.User{Login: user},
		)
		return string(perm), err
	}
	prProcessor := webhook.NewPullRequestProcessor(actions, getPermission)
	commentProcessor := webhook.NewCommentProcessor(actions, getPermission)
	dispatcher := webhook.NewEventDispatcher(prProcessor, commentProcessor)
	webhookHandler := webhook.NewWebhookServer(dispatcher, cfg.GitHub.WebhookSecret)

	httpServer := &http.Server{
		Addr:         cfg.Server.Address,
		Handler:      webhookHandler,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	logger.Infof("Mariner server starting", map[string]any{
		"address": cfg.Server.Address,
		"app_id":  cfg.GitHub.AppID,
		"format":  cfg.Logging.Format,
		"level":   cfg.Logging.Level,
	})

	go func() {
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatalf("Failed to start webhook server", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("Shutdown signal received, stopping server...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Errorf("HTTP server shutdown error", err)
	}
	webhookHandler.Wait()

	logger.Info("Mariner server stopped.")
}

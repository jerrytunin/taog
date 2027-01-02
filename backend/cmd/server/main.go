package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/jerrytunin/taog/internal/api"
	"github.com/jerrytunin/taog/internal/config"
	"github.com/jerrytunin/taog/internal/db"
)

func main() {
	migrateTexts := flag.Bool("migrate-texts", false, "compact legacy inline files.extracted_text into file_texts table and exit")
	flag.Parse()

	cfg := config.Load()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if *migrateTexts {
		res, err := db.MigrateExtractedText(ctx, cfg.DBPath)
		if err != nil {
			log.Fatalf("migrate-texts: %v", err)
		}
		if res.AlreadySplit {
			log.Printf("migrate-texts: already using split file_texts schema (bytes=%d, elapsed=%s)", res.BytesAfter, res.Elapsed.Round(time.Millisecond))
			return
		}
		log.Printf("migrate-texts: done files_copied=%d texts_copied=%d bytes_before=%d bytes_after=%d backup_path=%s elapsed=%s",
			res.FilesCopied, res.TextsCopied, res.BytesBefore, res.BytesAfter, res.BackupPath, res.Elapsed.Round(time.Millisecond))
		return
	}

	store, err := db.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer store.Close()

	handler := api.NewServer(cfg, store)
	handler.StartScheduler()
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("taog backend listening on %s (db=%s)", cfg.Addr, cfg.DBPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
	if err := handler.Shutdown(10 * time.Second); err != nil {
		log.Printf("background job shutdown error: %v", err)
	}
}

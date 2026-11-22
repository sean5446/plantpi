package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	logs := newLogBuffer(1000)
	log.SetOutput(io.MultiWriter(os.Stderr, logs))

	cfg, err := LoadConfig(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	writers := []io.Writer{os.Stderr, logs}
	if cfg.LogFile != "" {
		fileLog, err := newRotatingLog(cfg.LogFile, cfg.LogMaxMB, cfg.LogKeep)
		if err != nil {
			log.Fatalf("log file: %v", err)
		}
		defer fileLog.Close()
		writers = append(writers, fileLog)
	}
	log.SetOutput(io.MultiWriter(writers...))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var sampler source
	var plugCtl Actuator

	if cfg.Demo {
		sampler = NewDemoSampler(cfg.Soil, cfg.DemoFaults)
		plugCtl = NewDemoPlug()
		log.Printf("demo mode: simulated sensors and plug; no hardware or network calls")
	} else {
		sampler = newRealSampler(cfg)
		realPlug := NewPlugController(cfg.Plug, cfg.PlugHost)
		go realPlug.Connect(ctx)
		plugCtl = realPlug
	}
	defer sampler.Close()

	reader := NewSensor(sampler, cfg.Soil)
	go reader.Run(ctx, cfg.Sample)

	timer := NewTimer(plugCtl)
	go timer.Run(ctx)

	history, err := openStore(cfg.DB)
	if err != nil {
		log.Fatalf("history: %v", err)
	}
	defer history.Close()
	go func() {
		ticker := time.NewTicker(cfg.Sample)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := history.Save(reader.Snapshot(), plugCtl.Snapshot()); err != nil {
					log.Printf("history: %v", err)
				}
			}
		}
	}()

	web, err := NewServer(reader, plugCtl, timer, history, logs, cfg.Demo)
	if err != nil {
		log.Fatalf("web: %v", err)
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           web.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}()

	log.Printf("plantpi listening on %s", cfg.Addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("http server: %v", err)
	}
}

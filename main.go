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

	"plantpi/internal/logging"
	"plantpi/internal/store"
)

func main() {
	logs := logging.NewBuffer(1000)
	log.SetOutput(io.MultiWriter(os.Stderr, logs))

	cfg, err := LoadConfig(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		PrintHelp(os.Stdout)
		return
	}
	if err != nil {
		log.Fatalf("config: %v (try --help)", err)
	}

	writers := []io.Writer{os.Stderr, logs}
	if cfg.LogFile != "" {
		fileLog, err := logging.NewRotatingLog(cfg.LogFile, cfg.LogMaxMB, cfg.LogKeep)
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
		plugCtl = NewPlugController(NewDemoPlugDriver(), "Demo WeMo Switch")
		log.Printf("demo mode: simulated sensors and plug; no hardware or network calls")
	} else {
		sampler = newRealSampler(cfg)
		driver, err := newPlugDriver(cfg.PlugKind, cfg.Plug, cfg.PlugHost)
		if err != nil {
			log.Fatal(err)
		}
		realPlug := NewPlugController(driver, cfg.Plug)
		go realPlug.Connect(ctx)
		plugCtl = realPlug
	}
	defer sampler.Close()

	reader := NewSensor(sampler, cfg.Soil)
	timer := NewTimer(plugCtl)
	cam := newCamera(cfg)
	cam.SetGate(growLightGate(timer))
	go logCameraDetection(ctx, cfg)

	history, err := store.Open(cfg.DB)
	if err != nil {
		log.Fatalf("history: %v", err)
	}
	defer history.Close()

	// Demo mode's flags deliberately sample below the page's floor.
	floor := minIntervalSeconds
	if cfg.Demo {
		floor = 1
	}
	settings := newSettingsManagerWithFloor(floor, loadSettings(history, defaultSettings(cfg), floor), history, reader, timer, cam)
	if err := settings.Apply(settings.Get()); err != nil {
		log.Fatalf("settings: %v", err)
	}
	go reader.Run(ctx, settings.Get().intervals())
	go timer.Run(ctx)
	go cam.Run(ctx)
	go runHistorySaver(ctx, settings, func() error {
		return history.Save(persistReading(reader.Snapshot(), plugCtl.Snapshot()))
	})

	web, err := NewServer(reader, plugCtl, timer, history, logs, settings, cfg.Demo)
	if err != nil {
		log.Fatalf("web: %v", err)
	}
	web.SetCamera(cam)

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

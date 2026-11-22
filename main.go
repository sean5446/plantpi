package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	cfg, err := LoadConfig(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var sampler Sampler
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

	web, err := NewServer(reader, plugCtl, timer, cfg.Demo)
	if err != nil {
		log.Fatalf("web: %v", err)
	}

	// No indicators are registered yet. A future status ring only needs to
	// implement Indicator and be added here; nothing else has to change.
	fanout := NewIndicatorFanout(func() SystemStatus {
		return BuildSystemStatus(reader, plugCtl, timer, web.host, cfg.Demo)
	})
	go fanout.Run(ctx, time.Second)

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

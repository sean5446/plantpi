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

	var reader SensorReader
	var plugCtl PlugControl

	if cfg.Demo {
		demoSensor := NewDemoSensor(cfg.Soil, cfg.DemoFaults)
		go demoSensor.Run(ctx, cfg.Sample)
		reader = demoSensor
		plugCtl = NewDemoPlug()
		log.Printf("demo mode: simulated sensors and plug; no hardware or network calls")
	} else {
		realSensor := NewSensor(cfg.Pin, cfg.I2CBus, cfg.ADCAddr, cfg.Soil)
		go realSensor.Run(ctx, cfg.Sample)
		reader = realSensor

		realPlug := NewPlugController(cfg.Plug, cfg.PlugHost)
		go realPlug.Connect(ctx)
		plugCtl = realPlug
	}

	timer := NewTimer(plugCtl)
	go timer.Run(ctx)

	web, err := NewServer(reader, plugCtl, timer, cfg.Demo)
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

package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

func main() {
	addr := flag.String("addr", ":8080", "HTTP listen address")
	plugName := flag.String("plug", "WeMo Switch", "WeMo friendly name to discover")
	plugHost := flag.String("plug-host", "", "WeMo host/IP instead of SSDP discovery")
	pin := flag.String("pin", "GPIO4", "DHT11 data pin (physical pin 7 on a Pi)")
	i2cBus := flag.String("i2c", "", "I2C bus for the light/ADC sensors (empty = first available)")
	adcAddrText := flag.String("adc-addr", "0x48", "I2C address of the ADS1115 for the soil probes")
	sampleInterval := flag.Duration("sample", 30*time.Second, "sensor sampling interval")
	soilNames := flag.String("soil-names", "soil1,soil2,soil3,soil4", "comma-separated probe names (AIN0..AIN3)")
	soilDry := flag.String("soil-dry", "", "comma-separated dry voltages, one per probe")
	soilWet := flag.String("soil-wet", "", "comma-separated wet voltages, one per probe")
	demo := flag.Bool("demo", false, "use simulated sensors and plug (safe local preview)")
	demoFaults := flag.Bool("demo-faults", true, "in demo mode, show an example disconnected and stale probe")
	flag.Parse()

	adcAddr, err := strconv.ParseUint(*adcAddrText, 0, 8)
	if err != nil {
		log.Fatalf("bad -adc-addr %q: %v", *adcAddrText, err)
	}
	soil, err := parseSoilConfig(*soilNames, *soilDry, *soilWet)
	if err != nil {
		log.Fatalf("bad soil config: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var reader SensorReader
	var plugCtl PlugControl

	if *demo {
		demoInterval := *sampleInterval
		if demoInterval > 2*time.Second {
			demoInterval = 2 * time.Second
		}
		demoSensor := NewDemoSensor(soil, *demoFaults)
		go demoSensor.Run(ctx, demoInterval)
		reader = demoSensor
		plugCtl = NewDemoPlug()
		log.Printf("demo mode: simulated sensors and plug; no hardware or network calls")
	} else {
		realSensor := NewSensor(*pin, *i2cBus, uint8(adcAddr), soil)
		go realSensor.Run(ctx, *sampleInterval)
		reader = realSensor

		realPlug := NewPlugController(*plugName, *plugHost)
		go realPlug.Connect(ctx)
		plugCtl = realPlug
	}

	timer := NewTimer(plugCtl)
	go timer.Run(ctx)

	web, err := NewServer(reader, plugCtl, timer, *demo)
	if err != nil {
		log.Fatalf("web: %v", err)
	}

	srv := &http.Server{
		Addr:              *addr,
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

	log.Printf("plantpi listening on %s", *addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("http server: %v", err)
	}
}

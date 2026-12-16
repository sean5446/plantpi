package main

import (
	"log"
	"time"

	"periph.io/x/conn/v3/i2c"
	"periph.io/x/conn/v3/i2c/i2creg"
	"periph.io/x/host/v3"

	"plantpi/internal/sensors"
)

// realSampler owns the hardware. A device that fails to initialize reports that
// error on every cycle instead of blocking the other readings.
type realSampler struct {
	soil []SoilConfig
	bus  interface{ Close() error }

	air    sensors.AirSensor
	airErr string

	veml    *sensors.VEML7700
	vemlErr string

	spectral *sensors.AS7343
	asErr    string

	adc    *sensors.ADS1115
	adcErr string
}

func newRealSampler(cfg Config) *realSampler {
	r := &realSampler{soil: cfg.Soil}

	// periph registers its bus and pin drivers here, and nothing can be
	// opened until it has run. This used to happen as a side effect of
	// constructing the DHT, which was already fragile and broke outright
	// once the I2C bus was opened first -- and would break again for an
	// I2C air sensor, where no DHT is constructed at all. So it is done
	// explicitly, before anything asks for a bus or a pin.
	//
	// A failure here is not fatal. On a board where the GPIO character
	// device is root-only, periph reports the pin drivers as failed while
	// the I2C driver registers perfectly well; treating that as fatal
	// would throw away every working sensor over one that is not.
	if _, err := host.Init(); err != nil {
		log.Printf("sensor: periph init (some drivers may be unavailable): %v", err)
	}

	// The bus is opened before the air sensor is built, because the air
	// sensor may itself live on it. A bus that fails to open is fatal to
	// the I2C devices but not to a one-wire DHT, so it is recorded and the
	// air sensor still gets its chance.
	bus, busErr := i2creg.Open(cfg.I2CBus)
	var airBus i2c.Bus
	if busErr != nil {
		msg := "I2C bus: " + busErr.Error()
		r.vemlErr, r.asErr, r.adcErr = msg, msg, msg
		log.Printf("sensor: %s", msg)
	} else {
		r.bus = bus
		airBus = bus
	}

	if dev, err := sensors.NewAirSensor(cfg.AirSensor, cfg.Pin, airBus); err != nil {
		r.airErr = err.Error()
		log.Printf("sensor: air sensor %s: %v", cfg.AirSensor, err)
	} else {
		r.air = dev
		log.Printf("sensor: air readings from %s", dev.Describe())
	}

	if busErr != nil {
		return r
	}

	if veml, err := sensors.NewVEML7700(bus); err != nil {
		r.vemlErr = err.Error()
		log.Printf("sensor: VEML7700: %v", err)
	} else {
		r.veml = veml
		log.Printf("sensor: VEML7700 found at 0x%02X", sensors.VEML7700Addr)
	}

	if spectral, err := sensors.NewAS7343(bus); err != nil {
		r.asErr = err.Error()
		log.Printf("sensor: AS7343: %v", err)
	} else {
		r.spectral = spectral
		log.Printf("sensor: AS7343 found at 0x%02X", sensors.AS7343Addr)
	}

	if adc, err := sensors.NewADS1115(bus, cfg.ADCAddr); err != nil {
		r.adcErr = err.Error()
		log.Printf("sensor: ADS1115: %v", err)
	} else {
		r.adc = adc
		log.Printf("sensor: ADS1115 at 0x%02X", cfg.ADCAddr)
	}

	return r
}

func (r *realSampler) Close() error {
	if r.air != nil {
		_ = r.air.Close()
	}
	if r.bus == nil {
		return nil
	}
	return r.bus.Close()
}

func (r *realSampler) Sample(snap *SensorSnapshot, now time.Time, kinds sampleKind) {
	if kinds&sampleDHT != 0 {
		if r.air == nil {
			markErr(&snap.DHTOK, &snap.DHTError, r.airErr)
		} else if humidity, temperature, err := r.air.ReadRetry(5); err != nil {
			markErr(&snap.DHTOK, &snap.DHTError, err.Error())
			log.Printf("sensor: air read: %v", err)
		} else {
			snap.TemperatureF = toF(temperature)
			snap.HumidityPct = humidity
			markOK(&snap.DHTOK, &snap.DHTError, &snap.dhtLastGood, now)
		}
	}

	if kinds&sampleLight != 0 {
		if r.veml == nil {
			markErr(&snap.VEMLOK, &snap.VEMLError, r.vemlErr)
		} else if lux, white, err := r.veml.Read(); err != nil {
			markErr(&snap.VEMLOK, &snap.VEMLError, err.Error())
			log.Printf("sensor: VEML7700 read: %v", err)
		} else {
			snap.Lux = lux
			snap.WhiteCount = white
			markOK(&snap.VEMLOK, &snap.VEMLError, &snap.vemlLastGood, now)
		}
	}

	if kinds&sampleSpectrum != 0 {
		if r.spectral == nil {
			markErr(&snap.ASOK, &snap.ASError, r.asErr)
		} else if channels, err := r.spectral.Read(); err != nil {
			markErr(&snap.ASOK, &snap.ASError, err.Error())
			log.Printf("sensor: AS7343 read: %v", err)
		} else {
			snap.Channels = append([]uint16(nil), channels...)
			markOK(&snap.ASOK, &snap.ASError, &snap.asLastGood, now)
		}
	}

	if kinds&sampleSoil == 0 {
		return
	}
	for i, probe := range r.soil {
		if i >= len(snap.Soil) {
			break
		}
		reading := &snap.Soil[i]
		if r.adc == nil {
			markErr(&reading.OK, &reading.Error, r.adcErr)
			continue
		}
		raw, voltage, err := r.adc.Read(probe.Channel)
		if err != nil {
			markErr(&reading.OK, &reading.Error, err.Error())
			log.Printf("sensor: soil %s: %v", probe.Name, err)
			continue
		}
		reading.Raw = raw
		reading.Voltage = voltage
		reading.Percent = moisturePercent(voltage, probe.DryV, probe.WetV)
		markOK(&reading.OK, &reading.Error, &reading.LastGood, now)
	}
}

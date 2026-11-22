package main

import (
	"log"
	"time"

	"periph.io/x/conn/v3/i2c/i2creg"
)

// realSampler owns the hardware. A device that fails to initialize reports that
// error on every cycle instead of blocking the other readings.
type realSampler struct {
	soil []SoilConfig
	bus  interface{ Close() error }

	dhtDev *dhtSensor
	dhtErr string

	veml    *veml7700
	vemlErr string

	spectral *as7343
	asErr    string

	adc    *ads1115
	adcErr string
}

func newRealSampler(cfg Config) *realSampler {
	r := &realSampler{soil: cfg.Soil}

	if dev, err := newDHTSensor(cfg.Pin, cfg.DHTType); err != nil {
		r.dhtErr = err.Error()
		log.Printf("sensor: %s on %s: %v", cfg.DHTType, cfg.Pin, err)
	} else {
		r.dhtDev = dev
		log.Printf("sensor: %s sampling on %s", cfg.DHTType, cfg.Pin)
	}

	bus, err := i2creg.Open(cfg.I2CBus)
	if err != nil {
		msg := "I2C bus: " + err.Error()
		r.vemlErr, r.asErr, r.adcErr = msg, msg, msg
		log.Printf("sensor: %s", msg)
		return r
	}
	r.bus = bus

	if veml, err := newVEML7700(bus); err != nil {
		r.vemlErr = err.Error()
		log.Printf("sensor: VEML7700: %v", err)
	} else {
		r.veml = veml
		log.Printf("sensor: VEML7700 found at 0x%02X", veml7700Addr)
	}

	if spectral, err := newAS7343(bus); err != nil {
		r.asErr = err.Error()
		log.Printf("sensor: AS7343: %v", err)
	} else {
		r.spectral = spectral
		log.Printf("sensor: AS7343 found at 0x%02X", as7343Addr)
	}

	if adc, err := newADS1115(bus, cfg.ADCAddr); err != nil {
		r.adcErr = err.Error()
		log.Printf("sensor: ADS1115: %v", err)
	} else {
		r.adc = adc
		log.Printf("sensor: ADS1115 at 0x%02X", cfg.ADCAddr)
	}

	return r
}

func (r *realSampler) Close() error {
	if r.dhtDev != nil {
		_ = r.dhtDev.Close()
	}
	if r.bus == nil {
		return nil
	}
	return r.bus.Close()
}

func (r *realSampler) Sample(snap *SensorSnapshot, now time.Time, kinds sampleKind) {
	if kinds&sampleDHT != 0 {
		if r.dhtDev == nil {
			markErr(&snap.DHTOK, &snap.DHTError, r.dhtErr)
		} else if humidity, temperature, err := r.dhtDev.ReadRetry(5); err != nil {
			markErr(&snap.DHTOK, &snap.DHTError, err.Error())
			log.Printf("sensor: DHT read: %v", err)
		} else {
			snap.TemperatureF = toF(temperature)
			snap.HumidityPct = humidity
			markOK(&snap.DHTOK, &snap.DHTError, &snap.dhtLastGood, now)
		}
	}

	if kinds&sampleLight != 0 {
		if r.veml == nil {
			markErr(&snap.VEMLOK, &snap.VEMLError, r.vemlErr)
		} else if lux, white, err := r.veml.read(); err != nil {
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
		} else if channels, err := r.spectral.read(); err != nil {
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
		raw, voltage, err := r.adc.read(probe.Channel)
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

package main

import (
	"context"
	"log"
	"sync"
	"time"

	dht "github.com/MichaelS11/go-dht"
	"periph.io/x/conn/v3/i2c/i2creg"
)

const (
	statusOK           = "ok"
	statusWarning      = "warning"
	statusDisconnected = "disconnected"
)

func statusFor(ok bool, lastGood *time.Time) string {
	if ok {
		return statusOK
	}
	if lastGood != nil {
		return statusWarning
	}
	return statusDisconnected
}

// SoilSnapshot is one calibrated capacitive probe.
type SoilSnapshot struct {
	Name     string     `json:"name"`
	Channel  int        `json:"channel"`
	Raw      int16      `json:"raw"`
	Voltage  float64    `json:"voltage"`
	Percent  float64    `json:"pct"`
	OK       bool       `json:"ok"`
	Error    string     `json:"error,omitempty"`
	Status   string     `json:"status"`
	LastGood *time.Time `json:"last_good,omitempty"`
	DryV     float64    `json:"dry_v"`
	WetV     float64    `json:"wet_v"`
}

// SensorSnapshot is a point-in-time copy of all sensor readings. Page requests
// and /status only read this, never the hardware.
type SensorSnapshot struct {
	TemperatureC float64 `json:"temperature_c"`
	HumidityPct  float64 `json:"humidity_pct"`
	DHTOK        bool    `json:"dht11_ok"`
	DHTError     string  `json:"dht11_error,omitempty"`
	DHTStatus    string  `json:"dht11_status"`

	Lux        float64 `json:"lux,omitempty"`
	WhiteCount uint16  `json:"veml7700_white_count,omitempty"`
	VEMLOK     bool    `json:"veml7700_ok"`
	VEMLError  string  `json:"veml7700_error,omitempty"`
	VEMLStatus string  `json:"veml7700_status"`

	Channels []uint16 `json:"as7343_channels,omitempty"`
	ASOK     bool     `json:"as7343_ok"`
	ASError  string   `json:"as7343_error,omitempty"`
	ASStatus string   `json:"as7343_status"`

	Soil []SoilSnapshot `json:"soil_sensors"`

	// Flat alias for probe 0, kept for anything already reading /status.
	MoisturePct     float64 `json:"soil_moisture_pct,omitempty"`
	MoistureVoltage float64 `json:"soil_moisture_v,omitempty"`
	MoistureRaw     int16   `json:"soil_moisture_raw,omitempty"`
	MoistureOK      bool    `json:"soil_moisture_ok"`
	MoistureError   string  `json:"soil_moisture_error,omitempty"`

	UpdatedAt  *time.Time `json:"updated_at,omitempty"`
	AgeSeconds *int       `json:"age_seconds,omitempty"`
	OK         bool       `json:"ok"`
	Status     string     `json:"status"`

	dhtLastGood  *time.Time `json:"-"`
	vemlLastGood *time.Time `json:"-"`
	asLastGood   *time.Time `json:"-"`
}

func initialSensorSnapshot(soil []SoilConfig) SensorSnapshot {
	snap := SensorSnapshot{
		DHTError:      "waiting for first reading",
		VEMLError:     "waiting for first reading",
		ASError:       "waiting for first reading",
		MoistureError: "waiting for first reading",
	}
	for _, config := range soil {
		snap.Soil = append(snap.Soil, SoilSnapshot{
			Name:    config.Name,
			Channel: config.Channel,
			DryV:    config.DryV,
			WetV:    config.WetV,
			Error:   "waiting for first reading",
		})
	}
	finalizeSensorSnapshot(&snap)
	return snap
}

// finalizeSensorSnapshot derives all warning/disconnected states from the
// individual OK flags and their last good timestamps.
func finalizeSensorSnapshot(snap *SensorSnapshot) {
	snap.DHTStatus = statusFor(snap.DHTOK, snap.dhtLastGood)
	snap.VEMLStatus = statusFor(snap.VEMLOK, snap.vemlLastGood)
	snap.ASStatus = statusFor(snap.ASOK, snap.asLastGood)
	for i := range snap.Soil {
		snap.Soil[i].Status = statusFor(snap.Soil[i].OK, snap.Soil[i].LastGood)
	}

	if len(snap.Soil) > 0 {
		first := snap.Soil[0]
		snap.MoisturePct = first.Percent
		snap.MoistureVoltage = first.Voltage
		snap.MoistureRaw = first.Raw
		snap.MoistureOK = first.OK
		snap.MoistureError = first.Error
	}

	allOK := snap.DHTOK && snap.VEMLOK && snap.ASOK
	for _, reading := range snap.Soil {
		allOK = allOK && reading.OK
	}
	snap.OK = allOK
	if allOK {
		snap.Status = statusOK
		return
	}
	anyOK := snap.DHTOK || snap.VEMLOK || snap.ASOK
	for _, reading := range snap.Soil {
		anyOK = anyOK || reading.OK
	}
	if anyOK {
		snap.Status = statusWarning
		return
	}
	snap.Status = statusDisconnected
}

type Sensor struct {
	pin     string
	i2cBus  string
	adcAddr uint8
	soil    []SoilConfig

	mu   sync.RWMutex
	snap SensorSnapshot
}

func NewSensor(pin, i2cBus string, adcAddr uint8, soil []SoilConfig) *Sensor {
	return &Sensor{
		pin:     pin,
		i2cBus:  i2cBus,
		adcAddr: adcAddr,
		soil:    soil,
		snap:    initialSensorSnapshot(soil),
	}
}

func (s *Sensor) update(fn func(*SensorSnapshot)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.snap)
	finalizeSensorSnapshot(&s.snap)
}

// Run samples the DHT11 on GPIO and the I2C sensors in one background loop.
// Any sensor that fails is reported in the snapshot; the others keep working.
func (s *Sensor) Run(ctx context.Context, interval time.Duration) {
	if interval < 3*time.Second {
		interval = 3 * time.Second
	}

	var dhtDev *dht.DHT
	if err := dht.HostInit(); err != nil {
		s.update(func(sn *SensorSnapshot) {
			sn.DHTError = "host init: " + err.Error()
		})
		log.Printf("sensor: periph host init: %v", err)
	} else {
		dev, err := dht.NewDHT(s.pin, dht.Celsius, "dht11")
		if err != nil {
			s.update(func(sn *SensorSnapshot) { sn.DHTError = err.Error() })
			log.Printf("sensor: DHT11 on %s: %v", s.pin, err)
		} else {
			dhtDev = dev
			log.Printf("sensor: DHT11 sampling on %s", s.pin)
		}
	}

	var veml *veml7700
	var spectral *as7343
	var adc *ads1115
	bus, err := i2creg.Open(s.i2cBus)
	if err != nil {
		msg := "I2C bus: " + err.Error()
		s.update(func(sn *SensorSnapshot) {
			sn.VEMLError = msg
			sn.ASError = msg
			for i := range sn.Soil {
				sn.Soil[i].Error = msg
			}
		})
		log.Printf("sensor: %s", msg)
	} else {
		defer bus.Close()

		veml, err = newVEML7700(bus)
		if err != nil {
			s.update(func(sn *SensorSnapshot) { sn.VEMLError = err.Error() })
			log.Printf("sensor: VEML7700: %v", err)
		} else {
			log.Printf("sensor: VEML7700 found at 0x%02X", veml7700Addr)
		}

		spectral, err = newAS7343(bus)
		if err != nil {
			s.update(func(sn *SensorSnapshot) { sn.ASError = err.Error() })
			log.Printf("sensor: AS7343: %v", err)
		} else {
			log.Printf("sensor: AS7343 found at 0x%02X", as7343Addr)
		}

		adc, err = newADS1115(bus, s.adcAddr)
		if err != nil {
			s.update(func(sn *SensorSnapshot) {
				for i := range sn.Soil {
					sn.Soil[i].Error = err.Error()
				}
			})
			log.Printf("sensor: ADS1115: %v", err)
		} else {
			log.Printf("sensor: ADS1115 at 0x%02X", s.adcAddr)
		}
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		now := time.Now()
		if dhtDev != nil {
			s.sampleDHT(dhtDev, now)
		}
		if veml != nil {
			s.sampleVEML(veml, now)
		}
		if spectral != nil {
			s.sampleAS(spectral, now)
		}
		if adc != nil {
			s.sampleSoil(adc, now)
		}
		s.markUpdated(now)

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Sensor) sampleDHT(dev *dht.DHT, now time.Time) {
	humidity, temperature, err := dev.ReadRetry(11)
	if err != nil {
		s.update(func(sn *SensorSnapshot) {
			sn.DHTOK = false
			sn.DHTError = err.Error()
		})
		log.Printf("sensor: DHT11 read: %v", err)
		return
	}
	s.update(func(sn *SensorSnapshot) {
		sn.TemperatureC = temperature
		sn.HumidityPct = humidity
		sn.DHTOK = true
		sn.DHTError = ""
		stamp := now
		sn.dhtLastGood = &stamp
	})
}

func (s *Sensor) sampleVEML(dev *veml7700, now time.Time) {
	lux, white, err := dev.read()
	if err != nil {
		s.update(func(sn *SensorSnapshot) {
			sn.VEMLOK = false
			sn.VEMLError = err.Error()
		})
		log.Printf("sensor: VEML7700 read: %v", err)
		return
	}
	s.update(func(sn *SensorSnapshot) {
		sn.Lux = lux
		sn.WhiteCount = white
		sn.VEMLOK = true
		sn.VEMLError = ""
		stamp := now
		sn.vemlLastGood = &stamp
	})
}

func (s *Sensor) sampleAS(dev *as7343, now time.Time) {
	channels, err := dev.read()
	if err != nil {
		s.update(func(sn *SensorSnapshot) {
			sn.ASOK = false
			sn.ASError = err.Error()
		})
		log.Printf("sensor: AS7343 read: %v", err)
		return
	}
	s.update(func(sn *SensorSnapshot) {
		sn.Channels = append([]uint16(nil), channels...)
		sn.ASOK = true
		sn.ASError = ""
		stamp := now
		sn.asLastGood = &stamp
	})
}

func (s *Sensor) sampleSoil(adc *ads1115, now time.Time) {
	for _, config := range s.soil {
		raw, voltage, err := adc.read(config.Channel)
		index := config.Channel
		if err != nil {
			s.update(func(sn *SensorSnapshot) {
				if index >= len(sn.Soil) {
					return
				}
				sn.Soil[index].OK = false
				sn.Soil[index].Error = err.Error()
			})
			log.Printf("sensor: soil %s: %v", config.Name, err)
			continue
		}
		stamp := now
		s.update(func(sn *SensorSnapshot) {
			if index >= len(sn.Soil) {
				return
			}
			sn.Soil[index].Raw = raw
			sn.Soil[index].Voltage = voltage
			sn.Soil[index].Percent = moisturePercent(voltage, config.DryV, config.WetV)
			sn.Soil[index].OK = true
			sn.Soil[index].Error = ""
			sn.Soil[index].LastGood = &stamp
		})
	}
}

func (s *Sensor) markUpdated(now time.Time) {
	s.update(func(sn *SensorSnapshot) {
		if sn.OK {
			stamp := now
			sn.UpdatedAt = &stamp
		}
	})
}

func (s *Sensor) Snapshot() SensorSnapshot {
	s.mu.RLock()
	snap := s.snap
	s.mu.RUnlock()
	prepareSnapshot(&snap)
	return snap
}

func prepareSnapshot(snap *SensorSnapshot) {
	snap.Channels = append([]uint16(nil), snap.Channels...)
	snap.Soil = append([]SoilSnapshot(nil), snap.Soil...)
	if snap.UpdatedAt != nil {
		age := int(time.Since(*snap.UpdatedAt).Seconds())
		if age < 0 {
			age = 0
		}
		snap.AgeSeconds = &age
	}
}

package sensors

import "math"

// VapourPressureDeficitKPa is how much more water the air could hold at this
// temperature, in kPa. It is what a plant's transpiration actually responds
// to: relative humidity alone says nothing without the temperature beside it,
// because the same 50 % is a mild day at 18 °C and a desiccating one at 30 °C.
//
// This is *air* VPD. Leaf VPD is the figure growing guides quote, and it needs
// the leaf's own temperature, which runs a degree or two below air under
// lights. Without a leaf sensor there is no honest way to produce it, so this
// deliberately reports the one it can measure.
func VapourPressureDeficitKPa(temperatureF, humidityPct float64) float64 {
	if humidityPct < 0 {
		humidityPct = 0
	}
	if humidityPct > 100 {
		humidityPct = 100
	}
	celsius := (temperatureF - 32) * 5 / 9
	deficit := saturationVapourPressureKPa(celsius) * (1 - humidityPct/100)
	if deficit < 0 {
		return 0
	}
	return deficit
}

// saturationVapourPressureKPa is the Tetens approximation, which is accurate
// to well under a percent across any temperature a houseplant will see.
func saturationVapourPressureKPa(celsius float64) float64 {
	return 0.61078 * math.Exp(17.27*celsius/(celsius+237.3))
}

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

// LeafOffsetC is how far a transpiring leaf sits below the air around it.
// Evaporation cools the leaf, and two degrees is the convention growers use
// where no leaf sensor exists. It is an assumption, not a measurement, and
// radiant heat from a lamp close overhead works against it.
const LeafOffsetC = 2.0

// LeafVapourPressureDeficitKPa estimates the deficit at the leaf surface,
// which is the figure every published growing range is quoted in.
//
// It differs from the air figure in one term: the saturation pressure is
// taken at the leaf's temperature rather than the air's, while the water
// actually in the air is the same for both. Because the leaf is cooler it
// saturates sooner, so leaf VPD always reads below air VPD -- by about
// 0.25 kPa at 18 C and 0.45 kPa at 30 C. Comparing an air figure against a
// leaf range therefore overstates the stress, which is exactly the mistake
// this function exists to stop.
func LeafVapourPressureDeficitKPa(temperatureF, humidityPct float64) float64 {
	if humidityPct < 0 {
		humidityPct = 0
	}
	if humidityPct > 100 {
		humidityPct = 100
	}
	airC := (temperatureF - 32) * 5 / 9
	inTheAir := saturationVapourPressureKPa(airC) * humidityPct / 100
	deficit := saturationVapourPressureKPa(airC-LeafOffsetC) - inTheAir
	if deficit < 0 {
		return 0
	}
	return deficit
}

// LeafToAirKPa is the gap between the two at this temperature: what to add
// to a leaf-VPD threshold to draw it on an air-VPD scale. It depends only on
// the air temperature, not on the humidity.
func LeafToAirKPa(temperatureF float64) float64 {
	airC := (temperatureF - 32) * 5 / 9
	return saturationVapourPressureKPa(airC) - saturationVapourPressureKPa(airC-LeafOffsetC)
}

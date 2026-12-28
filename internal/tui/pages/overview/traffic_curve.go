package overview

import "math"

// Each curve covers a single interval of continuous observations. Its
// abscissas are strictly increasing, even if two points share a pixel.
type trafficCurve struct {
	x, y, slope []float64
}

func newTrafficCurve(x, y []float64) trafficCurve {
	curve := trafficCurve{x: x, y: y, slope: make([]float64, len(x))}
	if len(x) < 2 {
		return curve
	}
	h, delta := make([]float64, len(x)-1), make([]float64, len(x)-1)
	for i := range h {
		h[i] = x[i+1] - x[i]
		delta[i] = (y[i+1] - y[i]) / h[i]
	}
	if len(x) == 2 {
		curve.slope[0], curve.slope[1] = delta[0], delta[0]
		return curve
	}
	endpoint := func(hereH, nextH, hereD, nextD float64) float64 {
		m := ((2*hereH+nextH)*hereD - hereH*nextD) / (hereH + nextH)
		if m*hereD <= 0 {
			return 0
		}
		if hereD*nextD < 0 && math.Abs(m) > 3*math.Abs(hereD) {
			return 3 * hereD
		}
		return m
	}
	curve.slope[0] = endpoint(h[0], h[1], delta[0], delta[1])
	last := len(h) - 1
	curve.slope[len(x)-1] = endpoint(h[last], h[last-1], delta[last], delta[last-1])
	for i := 1; i < len(x)-1; i++ {
		if delta[i-1]*delta[i] <= 0 {
			curve.slope[i] = 0
			continue
		}
		w1, w2 := 2*h[i]+h[i-1], h[i]+2*h[i-1]
		curve.slope[i] = (w1 + w2) / (w1/delta[i-1] + w2/delta[i])
	}
	return curve
}

// evaluate uses the unmodified source rates and shape-preserving cubic Hermite
// interpolation. Clamping only protects the local range against floating point
// roundoff; the slope construction already guarantees the interval's bounds.
func (curve trafficCurve) evaluate(interval int, at float64) float64 {
	h := curve.x[interval+1] - curve.x[interval]
	t := max(0, min(1, (at-curve.x[interval])/h))
	t2, t3 := t*t, t*t*t
	value := (2*t3-3*t2+1)*curve.y[interval] + (t3-2*t2+t)*h*curve.slope[interval] +
		(-2*t3+3*t2)*curve.y[interval+1] + (t3-t2)*h*curve.slope[interval+1]
	low, high := min(curve.y[interval], curve.y[interval+1]), max(curve.y[interval], curve.y[interval+1])
	return max(low, min(high, value))
}

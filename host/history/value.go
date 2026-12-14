package history

import (
	"fmt"
	"math"
	"time"
)

// numeric converts a metric value to a plottable number; booleans become
// 0/1. ok is false for strings, bytes and nil.
func numeric(v any) (float64, bool) {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case float32:
		f = float64(n)
	case int:
		f = float64(n)
	case int8:
		f = float64(n)
	case int16:
		f = float64(n)
	case int32:
		f = float64(n)
	case int64:
		f = float64(n)
	case uint:
		f = float64(n)
	case uint8:
		f = float64(n)
	case uint16:
		f = float64(n)
	case uint32:
		f = float64(n)
	case uint64:
		f = float64(n)
	case bool:
		if n {
			f = 1
		}
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// maxStringPoint bounds the strings kept as samples.
const maxStringPoint = 1024

// NewPoint builds the point of a metric sample.
func NewPoint(t time.Time, v any) Point {
	p := Point{T: t}
	if f, ok := numeric(v); ok {
		p.V = &f
		return p
	}
	switch s := v.(type) {
	case nil:
	case string:
		if len(s) > maxStringPoint {
			// Long texts (a driver configuration file...) are not history.
			p.S = fmt.Sprintf("%d bytes", len(s))
		} else {
			p.S = s
		}
	case []byte:
		p.S = fmt.Sprintf("%d bytes", len(s))
	default:
		p.S = fmt.Sprint(s)
	}
	return p
}

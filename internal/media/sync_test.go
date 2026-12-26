package media

import (
	"math/rand/v2"
	"testing"
	"time"
)

// TestSync 交换两段已知时差的音频能量序列，验证偏移方向随之反转，并验证静音不能产生匹配
func TestSync(t *testing.T) {
	rng := rand.New(rand.NewPCG(117, 842))
	x := make([]float32, 850)
	for i := range x {
		x[i] = rng.Float32() * 0.1
	}
	y := x[132:]
	for _, tc := range []struct {
		a, b []float32
		ms   int
	}{{x, y, 1320}, {y, x, -1320}} {
		match, err := correlate(t.Context(), tc.a, tc.b)
		if err != nil || match.Lag != time.Duration(tc.ms)*time.Millisecond {
			t.Fatal(match, err)
		}
	}
	if _, err := correlate(t.Context(), x, make([]float32, len(x))); err == nil {
		t.Fatal("silent input")
	}
}

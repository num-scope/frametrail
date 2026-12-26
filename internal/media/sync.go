package media

import (
	"context"
	"errors"
	"math"
	"time"
)

// Match 记录声音对齐得到的起点差和对应的相关系数
type Match struct {
	// Lag 表示 B 的开始时间减去 A 的开始时间，正值说明 B 较晚开始
	Lag         time.Duration
	Correlation float64
}

// Compare 通过两段视频开头的共同声音估算起点差，音轨不可用或结果不可靠时返回错误
func Compare(ctx context.Context, a, b string) (Match, error) {
	x, err := readEnergy(a)
	if err != nil {
		return Match{}, err
	}
	if ctx.Err() != nil {
		return Match{}, ctx.Err()
	}
	y, err := readEnergy(b)
	if err != nil {
		return Match{}, err
	}
	return correlate(ctx, x, y)
}

// onset 从对数能量中减去移动基线，仅保留向上的变化，减少持续背景声和录音增益差异的影响
func onset(data []float32) []float64 {
	out := make([]float64, len(data))
	var base float64
	for i, e := range data {
		v := math.Log1p(float64(e) * 1e6)
		if i == 0 {
			base = v
		}
		base += 0.1 * (v - base)
		out[i] = math.Max(0, v-base)
	}
	return out
}

// correlate 以 10 毫秒为步长比较两条能量序列的重叠区间，拒绝低相关或有多个相近峰值的结果
func correlate(ctx context.Context, x, y []float32) (Match, error) {
	a, b := onset(x), onset(y)
	// 足够长的共同片段能降低偶然匹配的概率，短视频也至少要重叠 2.2 秒
	required := max(220, min(len(a), len(b))/5)
	if min(len(a), len(b)) < required {
		return Match{}, errors.New("片段过短，至少需要 2.2 秒共同声音")
	}
	var best Match
	type peak struct {
		lag   int
		score float64
	}
	var peaks []peak
	winner := 0
	for lag := required - len(b); lag <= len(a)-required; lag++ {
		if err := ctx.Err(); err != nil {
			return Match{}, err
		}
		// 正偏移表示 B 开始较晚，比较时先跳过 A 中早于 B 的部分
		i, j := max(0, lag), max(0, -lag)
		n := min(len(a)-i, len(b)-j)
		var xx, yy, xy, sx, sy float64
		for k := 0; k < n; k++ {
			u, v := a[i+k], b[j+k]
			xx += u * u
			yy += v * v
			xy += u * v
			sx += u
			sy += v
		}
		f := float64(n)
		// 按当前重叠区间去均值，能量几乎没有变化时跳过该偏移，避免放大微小噪声
		xx -= sx * sx / f
		yy -= sy * sy / f
		if min(xx, yy) < 0.002*f {
			continue
		}
		score := (xy - sx*sy/f) / math.Sqrt(xx*yy)
		if score > 0.25 {
			peaks = append(peaks, peak{lag, score})
		}
		if score > best.Correlation {
			winner = lag
			best = Match{time.Duration(lag) * 10 * time.Millisecond, score}
		}
	}
	if best.Correlation < 0.46 {
		return Match{}, errors.New("未匹配到可靠的共同声音，可手动校时")
	}
	// 相邻采样点可能属于同一声响，只有相距超过 100 毫秒的峰值才作为独立候选
	for _, p := range peaks {
		if math.Abs(float64(p.lag-winner)) > 10 && p.score > best.Correlation-0.065 {
			return Match{}, errors.New("有多个相似片段，无法唯一确定时间差")
		}
	}
	return best, nil
}

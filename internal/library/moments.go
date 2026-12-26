package library

import (
	"math/bits"
	"slices"
	"time"
)

// Angles 从按校正时间升序排列的素材中，为每项寻找时间相近或时段重叠的其他来源画面
//
// 缺少拍摄时间的素材不参与匹配，返回的候选关系也不保证双向一致
func (a Album) Angles(sorted []Item) map[string]string {
	out := make(map[string]string)
	if len(a.Tracks) < 2 {
		return out
	}
	score := make([]time.Duration, len(sorted))
	ends := make([]time.Time, len(sorted))
	// 最近拍摄和最晚结束各保留两个不同来源，首选与当前素材同源时仍有备选
	recent, longest := [2]int{-1, -1}, [2]int{-1, -1}
	for i, v := range sorted {
		if v.Fallback {
			continue
		}
		start := a.Time(v)
		ends[i] = start.Add(v.Duration)
		for _, j := range [4]int{recent[0], recent[1], longest[0], longest[1]} {
			if j < 0 || sorted[j].Source == v.Source {
				continue
			}
			u := sorted[j]
			delta := start.Sub(a.Time(u))
			if delta > 2*time.Second && !start.Before(ends[j]) {
				continue
			}
			// 给时间相近但没有重叠的视频候选增加代价，优先选择重叠片段或片段内的照片
			cost := delta
			if !start.Before(ends[j]) && (v.Movie || u.Movie) {
				cost += time.Hour * 24
			}
			if out[v.ID] == "" || cost < score[i] {
				out[v.ID] = u.ID
				score[i] = cost
			}
			if out[u.ID] == "" || cost < score[j] {
				out[u.ID] = v.ID
				score[j] = cost
			}
		}
		if recent[0] < 0 || sorted[recent[0]].Source != v.Source {
			recent[1] = recent[0]
		}
		recent[0] = i
		if v.Movie && v.Duration > 0 {
			first, second := longest[0], longest[1]
			switch {
			case first < 0:
				longest[0] = i
			case sorted[first].Source == v.Source:
				if ends[i].After(ends[first]) {
					longest[0] = i
				}
			case ends[i].After(ends[first]):
				longest = [2]int{i, first}
			case second < 0 || ends[i].After(ends[second]):
				longest[1] = i
			}
		}
	}
	// 连拍开头可能还没有其他来源的画面，反向扫描补齐稍后出现的候选，避免逐项回查整组连拍
	recent = [2]int{-1, -1}
	for i := len(sorted) - 1; i >= 0; i-- {
		v := sorted[i]
		if v.Fallback {
			continue
		}
		for _, j := range recent {
			if j < 0 || sorted[j].Source == v.Source {
				continue
			}
			start := a.Time(sorted[j])
			cost := start.Sub(a.Time(v))
			if cost > 2*time.Second && !start.Before(ends[i]) {
				continue
			}
			if !start.Before(ends[i]) && (v.Movie || sorted[j].Movie) {
				cost += time.Hour * 24
			}
			if out[v.ID] == "" || cost < score[i] {
				out[v.ID] = sorted[j].ID
				score[i] = cost
			}
		}
		if recent[0] < 0 || sorted[recent[0]].Source != v.Source {
			recent[1] = recent[0]
		}
		recent[0] = i
	}
	return out
}

// Estimate 记录目标来源的建议绝对偏移、支持该结果的照片对数和参与比对的两个来源
type Estimate struct {
	Offset            time.Duration
	Matches           int
	Reference, Target string
}

// EstimateOffset 用唯一匹配的照片对估算目标来源相对参照时间线的偏移，取时差中位数
//
// 有效样本不足、时差分散或拍摄跨度过短时返回 false，由用户手动核对
func (a Album) EstimateOffset(reference, target string) (Estimate, bool) {
	if reference == target {
		return Estimate{}, false
	}
	buckets := make(map[uint32][]int)
	// 排除缺少拍摄时间的照片、视频及明暗变化过于单一的画面
	eligible := func(v Item) bool {
		n := bits.OnesCount64(v.Visual)
		return !v.Fallback && !v.Movie && n >= 12 && n <= 52
	}
	// 将 64 位指纹分成四段，最多三位不同的指纹至少有一段完全相同，段号也计入索引键
	band := func(hash uint64, i int) uint32 { return uint32(i)<<16 | uint32(uint16(hash>>(16*i))) }
	for i, v := range a.Items {
		if v.Source != reference || !eligible(v) {
			continue
		}
		for k := range 4 {
			key := band(v.Visual, k)
			// 保留第 33 条作为过密标记，查询时跳过这个桶，限制连拍场景的候选数量
			if len(buckets[key]) <= 32 {
				buckets[key] = append(buckets[key], i)
			}
		}
	}
	type sample struct {
		idx   int
		delta time.Duration
	}
	var tentative []sample
	used := make(map[int]int)
	for _, v := range a.Items {
		if v.Source != target || !eligible(v) {
			continue
		}
		found := -1
		for k := range 4 {
			candidates := buckets[band(v.Visual, k)]
			if len(candidates) > 32 {
				continue
			}
			for _, j := range candidates {
				if j == found || bits.OnesCount64(a.Items[j].Visual^v.Visual) > 3 {
					continue
				}
				if found >= 0 {
					found = -2
					break
				}
				found = j
			}
			if found == -2 {
				break
			}
		}
		if found < 0 {
			continue
		}
		used[found]++
		delta := a.Time(a.Items[found]).Sub(v.Captured)
		tentative = append(tentative, sample{found, delta})
	}
	// 反向检查一对一关系，多个目标画面指向同一参照照片时全部舍弃
	samples := tentative[:0]
	for _, s := range tentative {
		if used[s.idx] == 1 && s.delta.Abs() <= 366*24*time.Hour {
			samples = append(samples, s)
		}
	}
	if len(samples) < 3 {
		return Estimate{}, false
	}
	slices.SortFunc(samples, func(a, b sample) int {
		if a.delta == b.delta {
			return 0
		}
		if a.delta < b.delta {
			return -1
		}
		return 1
	})
	median := samples[len(samples)/2].delta
	var earliest, latest time.Time
	votes := 0
	for _, s := range samples {
		if (s.delta - median).Abs() > 1500*time.Millisecond {
			continue
		}
		when := a.Items[s.idx].Captured
		if earliest.IsZero() || when.Before(earliest) {
			earliest = when
		}
		if latest.IsZero() || when.After(latest) {
			latest = when
		}
		votes++
	}
	// 要求至少三对照片支持同一时差，且覆盖足够长的拍摄时段，减少短时连拍产生的误判
	if votes < 3 || votes*10 < len(samples)*7 || latest.Sub(earliest) < 30*time.Second {
		return Estimate{}, false
	}
	return Estimate{median.Round(time.Millisecond), votes, reference, target}, true
}

package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	d "github.com/num-scope/frametrail/internal/desktop"
	lib "github.com/num-scope/frametrail/internal/library"
	"github.com/num-scope/frametrail/internal/media"
)

// clip 保存一个预览项的可用路径、时长和播放器，静态图片或无法播放的素材没有播放器
type clip struct {
	path   string
	player *ui.VideoPlayer
	length time.Duration
}

// playerGroup 以片段重叠区间的起点作为共同时间轴的零点，lag 为正表示 B 开始得更晚
type playerGroup struct {
	clips   []*clip
	lag     time.Duration
	span    *ui.Signal[time.Duration]
	elapsed *ui.Signal[float64]
}

// pause 暂停组内所有播放器，保留当前回放位置
func (g *playerGroup) pause() {
	for _, v := range g.clips {
		v.player.Pause()
	}
}

// origin 把共同时间轴的零点换算为第 i 段视频内的时间，较早开始的片段需跳过前段
func (g *playerGroup) origin(i int) time.Duration {
	if i == 0 {
		return max(g.lag, 0)
	}
	return max(-g.lag, 0)
}

// seek 将目标时间限制在共同区间内，分别加上各片段的起点后同步跳转
func (g *playerGroup) seek(pos time.Duration) {
	pos = max(0, min(pos, g.span.Peek()))
	for i, v := range g.clips {
		v.player.Seek(pos + g.origin(i))
	}
	g.elapsed.Set(pos.Seconds())
}

// overlap 计算指定起点差下可同步播放的时长，单片返回自身时长，无重叠时返回零
func (g *playerGroup) overlap(lag time.Duration) time.Duration {
	span := g.clips[0].length
	if len(g.clips) == 2 {
		span = min(span-max(lag, 0), g.clips[1].length-max(-lag, 0))
	}
	return max(span, 0)
}

// reset 仅在新偏移仍有重叠区间时暂停回放并跳到新的共同起点
func (g *playerGroup) reset(lag time.Duration) bool {
	span := g.overlap(lag)
	if span <= 0 {
		return false
	}
	g.pause()
	g.lag = lag
	g.span.Set(span)
	g.seek(0)
	return true
}

// controls 以首个播放器为时钟，驱动进度条和另一播放器的同步，并在视图销毁时停止轮询
func (g *playerGroup) controls() {
	lead := g.clips[0].player
	ctx := ui.Current()
	var cancel func()
	var tick func()
	tick = func() {
		if lead.Playing() || lead.Ended() {
			current := lead.Position() - g.origin(0)
			if lead.Ended() || current >= g.span.Peek() {
				g.pause()
				g.elapsed.Set(g.span.Peek().Seconds())
			} else {
				g.elapsed.Set(max(current, 0).Seconds())
				if len(g.clips) > 1 {
					other := g.clips[1].player
					ideal := g.origin(1) + current
					// 仅校正卡顿或跳转中断造成的明显偏差，避免在缓冲期间重复定位
					if !other.Buffering() && math.Abs((other.Position()-ideal).Seconds()) > 0.38 {
						other.Seek(ideal)
					}
				}
			}
		}
		cancel = ctx.After(160*time.Millisecond, tick)
	}
	cancel = ctx.After(160*time.Millisecond, tick)
	ui.OnCleanup(func() { cancel() })
	ui.Row().Style(s.Gap(10), d.Fixed, s.Height(35)).Children(func() {
		ui.Button(func() string {
			if lead.IsPlaying() {
				return "暂停"
			}
			return "播放"
		}).Style(s.Height(32), s.MinWidth(62)).OnClick(func() {
			if lead.Playing() {
				g.pause()
				return
			}
			if g.elapsed.Peek() >= g.span.Peek().Seconds()-0.04 {
				g.seek(0)
			} else {
				g.seek(time.Duration(g.elapsed.Peek() * 1e9))
			}
			for _, v := range g.clips {
				v.player.Play()
			}
		})
		ui.Text(func() string { return duration(time.Duration(g.elapsed.Get() * 1e9)) }).Style(d.Caption)
		ui.Dynamic(func() {
			ui.Slider(g.elapsed, 0, max(0.01, g.span.Get().Seconds())).Label("共同时间轴").Style(d.Flex).OnChange(func() { g.seek(time.Duration(g.elapsed.Peek() * 1e9)) })
		})
		ui.Text(func() string { return duration(g.span.Get()) }).Style(d.Caption)
		if len(g.clips) == 2 {
			channel := ui.NewSignal(0)
			ui.Segmented(channel, "听 A", "听 B").OnChange(func() {
				for i, v := range g.clips {
					v.player.SetMuted(i != channel.Peek())
				}
			})
		}
	})
}

// still 在后台解码限定尺寸的照片预览，并分别显示加载和解码失败状态
func still(path string) {
	ui.Errored(func(_ error, _ func()) { ui.Text("无法预览此原件").Style(s.TextColor(d.White)) }, func() {
		ui.Loading(func() { ui.Text("正在解码…").Style(s.TextColor(d.White)) }, func() {
			img := ui.NewAsync(func() string { return path }, func(ctx context.Context, path string) (*ui.Bitmap, error) {
				v, err := media.Inspect(path, false, 1680)
				if err != nil {
					return nil, err
				}
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return ui.DecodeBitmap(v.JPEG)
			})
			ui.Image(func() ui.ImageSource { return img.Get() }).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
		})
	})
}

// preview 展示一项素材或两项并排素材，按可用的视频轨道创建播放器并随视图释放
//
// 照片拍摄时间落在视频内时，将视频定位到对应画面
func (a *app) preview(b lib.Album, items []lib.Item) {
	pair := len(items) == 2
	clips := make([]*clip, len(items))
	var playable []*clip
	for i, v := range items {
		c := &clip{path: v.Path(), length: v.Duration}
		if v.Movie && c.path != "" {
			player, err := video.Open(c.path)
			if err == nil {
				c.player = player
				player.SetMuted(len(playable) > 0)
				player.Pause()
				ui.OnCleanup(player.Close)
				playable = append(playable, c)
			}
		}
		clips[i] = c
	}
	// 已同时拍摄或来自同一来源的照片只需对照，不展示无效的校时控件
	aligned := pair && !items[0].Movie && !items[1].Movie && b.Time(items[0]).Equal(b.Time(items[1]))
	adjustable := pair && (len(playable) == 2 || items[0].Source != items[1].Source && !aligned)
	size := ui.Current().Size()
	height := func() float32 {
		sh := size.Get().Height
		if pair {
			if !adjustable && len(playable) == 0 {
				return min(480, max(330, sh-248))
			}
			return min(300, max(220, sh-444))
		}
		if len(playable) > 0 {
			return min(488, max(320, sh-326))
		}
		return min(500, max(350, sh-278))
	}
	ui.Row().Style(s.Gap(12), d.Fixed).Children(func() {
		for i, v := range items {
			c := clips[i]
			ui.Column().Style(d.Flex, s.Gap(6)).Children(func() {
				ui.Box().Style(s.Height(height), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Background(coal), s.Radius(10), s.Overflow(s.Clip)).Children(func() {
					switch {
					case c.path == "":
						cachedPoster(a.store.Thumb(b.ID, v.ID))
					case c.player != nil:
						ui.Dynamic(func() {
							if c.player.Err() != nil {
								ui.Text("系统解码失败").Style(s.TextColor(d.White))
								return
							}
							ui.Video(c.player).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
							pausedPoster(c)
						})
					case v.Movie:
						ui.Text("无法播放此格式").Style(s.TextColor(d.White))
					default:
						still(c.path)
					}
				})
				ui.Row().Style(s.Gap(6)).Children(func() {
					name := b.Tracks[v.Source].Label
					if pair {
						ui.Box().Style(s.Width(24), s.Height(24), s.Radius(7), s.Background(tint), s.Align(s.Center), s.Justify(s.Center), d.Fixed).Children(func() {
							ui.Text(string(rune('A'+i))).Style(s.TextColor(blue), s.FontWeight(s.Bold))
						})
						name += "  ·  " + v.Name()
					}
					ui.Text(name).Style(d.Strong, s.SingleLine(true), d.Flex).Tooltip(c.path)
					d.Tool("在文件夹中显示 "+v.Name(), d.Folder, func() { mygo.Shell.ShowItemInFolder(c.path) }).Disabled(c.path == "")
				})
				stamp := b.Time(v).Format("2006-01-02 15:04:05.999")
				kind := "拍摄时间"
				if b.Tracks[v.Source].Offset != 0 {
					kind = "校正时间"
				}
				if v.Fallback && b.Tracks[v.Source].Offset == 0 {
					kind = "文件修改时间"
				}
				ui.Textf("%s   %s    ·    %d × %d", kind, stamp, v.Width, v.Height).Style(d.Caption, s.SingleLine(true))
			})
		}
	})
	var group *playerGroup
	if len(playable) > 0 {
		lag := time.Duration(0)
		if len(playable) == 2 && !items[0].Fallback && !items[1].Fallback {
			lag = b.Time(items[1]).Sub(b.Time(items[0]))
		}
		group = &playerGroup{clips: playable, lag: lag, elapsed: ui.NewSignal(0.0)}
		if group.overlap(lag) <= 0 {
			group.lag = 0
		}
		group.span = ui.NewSignal(group.overlap(group.lag))
		if group.lag != 0 {
			// 等待原生播放器挂载到显示区域后再跳转到共同起点
			ui.OnCleanup(ui.Current().After(100*time.Millisecond, func() { group.seek(0) }))
		}
		if pair && len(playable) == 1 && items[0].Movie != items[1].Movie && !items[0].Fallback && !items[1].Fallback {
			photo, movie := items[0], items[1]
			if photo.Movie {
				photo, movie = movie, photo
			}
			pos := b.Time(photo).Sub(b.Time(movie))
			if pos > 0 && pos < movie.Duration {
				ui.OnCleanup(ui.Current().After(100*time.Millisecond, func() { group.seek(pos) }))
			}
		}
		group.controls()
	}
	if pair {
		if adjustable {
			a.synchronization(b, items, group)
		}
		return
	}
	v := items[0]
	ui.Row().Style(s.Gap(12), d.Fixed).Children(func() {
		caption := fileSize(v.Files[0].Bytes)
		if len(v.Files) > 1 {
			caption += fmt.Sprintf("  ·  %d 份副本", len(v.Files)-1)
		}
		ui.Text(caption).Style(d.Caption)
		ui.Spacer()
		if !v.Fallback || len(b.Tracks) > 1 || b.Tracks[v.Source].Offset != 0 {
			d.Action("校正来源时间", adjust, false, func() { a.open("track", v.Source) })
		}
		if len(b.Items) < 2 {
			return
		}
		d.Action(func() string {
			p := a.selected.Peek()
			if p[0] == v.ID || p[1] == v.ID {
				return "取消选择"
			}
			if p[1] != "" {
				return "替换 B"
			}
			return "选入对照"
		}(), compare, true, func() { a.toggle(v.ID); a.close() })
	})
}

// synchronization 管理 B 相对 A 的起点差，手工调整和声音匹配仅影响预览
//
// 用户确认后将起点差换算为 B 整个来源的时间偏移
func (a *app) synchronization(b lib.Album, items []lib.Item, g *playerGroup) {
	first, second := items[0], items[1]
	both := g != nil && len(g.clips) == 2
	current := b.Time(second).Sub(b.Time(first)).Round(time.Millisecond)
	lag := current
	tip := ""
	if current != 0 {
		tip = "若两张照片拍于同一时刻，可将时差归零。"
	}
	if first.Movie || second.Movie {
		tip = "正值表示 B 开始得更晚。"
	}
	if both && g.lag != lag {
		lag = g.lag
		tip = "片段没有重叠，暂以片头对齐。"
	}
	if first.Fallback || second.Fallback {
		tip = "缺少拍摄时间，请核对文件修改时间后再校正。"
		if both {
			tip = "缺少拍摄时间，暂以片头对齐。"
		}
	}
	draft := ui.NewSignal(fmt.Sprintf("%.3f", lag.Seconds()))
	hint := ui.NewSignal(tip)
	busy := ui.NewSignal(false)
	ctx, cancel := context.WithCancel(context.Background())
	ui.OnCleanup(cancel)
	c := ui.Current()
	readLag := func() (time.Duration, bool) {
		secs, e := strconv.ParseFloat(strings.TrimSpace(draft.Peek()), 64)
		if e != nil || math.IsNaN(secs) || math.Abs(secs) > 366*86400 {
			hint.Set("请输入有效的秒数")
			return 0, false
		}
		return time.Duration(math.Round(secs*1000)) * time.Millisecond, true
	}
	d.Rule()
	ui.Row().Style(s.Gap(8), d.Fixed).Children(func() {
		label := "B − A 时差（秒）"
		if first.Movie || second.Movie {
			label = "B − A 起点差（秒）"
		}
		ui.Text(label).Style(d.Caption)
		ui.TextInput(draft).Label("起点差").Style(s.Width(115), s.Height(34)).Disabled(busy).OnChange(func() { hint.Set(tip) })
		ui.Button("归零").Style(s.Height(34)).Disabled(busy).OnClick(func() {
			draft.Set("0.000")
			hint.Set("")
			if both {
				g.reset(0)
			}
		})
		if both {
			ui.Button("预览偏移").Style(s.Height(34)).Disabled(busy).OnClick(func() {
				if v, ok := readLag(); ok {
					if g.reset(v) {
						hint.Set("已更新回放起点，尚未修改来源时间")
					} else {
						hint.Set("两个片段没有重叠时间")
					}
				}
			})
			ui.Button("按声音对齐").Style(s.Height(34)).Disabled(busy).OnClick(func() {
				g.pause()
				busy.Set(true)
				hint.Set("正在本机比对声音…")
				go func() {
					match, err := media.Compare(ctx, g.clips[0].path, g.clips[1].path)
					c.Post(func() {
						if ctx.Err() != nil {
							return
						}
						busy.Set(false)
						if err != nil {
							hint.Set(err.Error())
							return
						}
						if !g.reset(match.Lag) {
							hint.Set("未找到重叠时间")
							return
						}
						draft.Set(fmt.Sprintf("%.3f", match.Lag.Seconds()))
						hint.Set(fmt.Sprintf("声音相关度 %.2f，建议试听后再校正。", match.Correlation))
					})
				}()
			})
		}
		ui.Spacer()
		if first.Source != second.Source {
			apply := func() {
				v, ok := readLag()
				if !ok {
					return
				}
				if both && g.overlap(v) <= 0 {
					hint.Set("两个片段没有重叠时间，请调整起点差")
					return
				}
				offset, err := b.OffsetAt(first, second, v)
				if err == nil {
					err = a.updateTrack(second.Source, b.Tracks[second.Source].Label, offset)
				}
				if err != nil {
					hint.Set(err.Error())
				}
			}
			d.Action(fmt.Sprintf("校正 B 来源的 %d 项", a.current.Peek().counts[second.Source]), nil, true, apply).Disabled(func() bool {
				secs, err := strconv.ParseFloat(strings.TrimSpace(draft.Get()), 64)
				return busy.Get() || err == nil && math.Round(secs*1000) == float64(current.Milliseconds())
			})
		} else {
			ui.Text("同来源，仅作对照").Style(d.Caption)
		}
	})
	if first.Source != second.Source || both {
		ui.Show(func() bool { return hint.Get() != "" }, func() { ui.Text(hint).Style(d.Caption, s.MaxLines(2)) })
	}
}

// pausedPoster 暂停时在原生播放器上方显示定位时刻的静帧，保留播放器以便恢复播放
func pausedPoster(c *clip) {
	ui.Show(func() bool { return !c.player.Playing() }, func() {
		frame := ui.NewAsync(func() time.Duration { return c.player.Position().Round(10 * time.Millisecond) }, func(ctx context.Context, pos time.Duration) (*ui.Bitmap, error) {
			// 拖动进度条时先等待位置稳定，以便取消已过时的解码请求
			select {
			case <-ctx.Done():
				return nil, nil
			case <-time.After(95 * time.Millisecond):
			}
			at := max(0, min(pos, c.length-40*time.Millisecond))
			bytes, err := media.Frame(c.path, at, 1360)
			if ctx.Err() != nil || err != nil {
				return nil, nil
			}
			img, _ := ui.DecodeBitmap(bytes)
			return img, nil
		})
		ui.Dynamic(func() {
			if img := frame.Get(); img != nil {
				ui.Image(img).Fit(ui.Contain).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill), s.Background(coal))
			}
		})
	})
}

// cachedPoster 原件离线或变更时尝试显示缓存缩略图，并明确标注预览来自缓存
func cachedPoster(path string) {
	photo := ui.NewAsync(func() string { return path }, func(_ context.Context, p string) (*ui.Bitmap, error) {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, nil
		}
		thumb, _ := ui.DecodeBitmap(data)
		return thumb, nil
	})
	ui.Dynamic(func() {
		if img := photo.Get(); img != nil {
			ui.Image(img).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
		}
	})
	ui.Text("原件离线或已变更 · 仅显示缓存预览").Style(s.Position(s.Absolute), s.Bottom(15), s.Padding(8, 12), s.TextColor(d.White), s.Background(coal), s.Radius(7))
}
